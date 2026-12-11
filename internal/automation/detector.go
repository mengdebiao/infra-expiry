package automation

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/mengdebiao/infra-expiry/internal/outbound"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type DomainResult struct {
	Name         string  `json:"name"`
	RegisteredOn *string `json:"registered_on"`
	ExpiresOn    *string `json:"expires_on"`
	Authority    string  `json:"authority"`
}
type SSLResult struct {
	Host      string   `json:"host"`
	Port      int      `json:"port"`
	Protocol  string   `json:"protocol"`
	NotBefore string   `json:"not_before"`
	NotAfter  string   `json:"not_after"`
	Issuer    string   `json:"issuer"`
	Subject   string   `json:"subject"`
	DNSNames  []string `json:"dns_names"`
}
type DNSResult struct {
	Host string   `json:"host"`
	A    []string `json:"a"`
	AAAA []string `json:"aaaa"`
	MX   []string `json:"mx"`
	NS   []string `json:"ns"`
	TXT  []string `json:"txt"`
}
type Detector struct {
	client       *outbound.Client
	bootstrapURL string
	do           func(*http.Request) (*http.Response, error)
	dial         func(context.Context, string, string) (net.Conn, error)
	roots        *x509.CertPool
	resolver     *net.Resolver
	mu           sync.Mutex
	bootstrap    map[string]string
	bootstrapAt  time.Time
}

func newDetector(c platform.Config) (*Detector, error) {
	resolver := net.DefaultResolver
	if c.DNSProxyURL != "" {
		var e error
		resolver, e = outbound.ResolverViaProxy(c.DNSProxyURL)
		if e != nil {
			return nil, e
		}
	}
	client, e := outbound.NewWithDependencies(outbound.Policy{AllowPrivateNetworks: c.AllowPrivateNetworks, RequestTimeout: 15 * time.Second, DialTimeout: 8 * time.Second, MaxResponseBytes: 2 << 20}, outbound.Dependencies{Resolver: resolver})
	if e != nil {
		return nil, e
	}
	return &Detector{client: client, bootstrapURL: "https://data.iana.org/rdap/dns.json", do: client.Do, dial: client.DialContext, resolver: resolver}, nil
}
func (d *Detector) Close() { d.client.CloseIdleConnections() }
func host(input string) (string, error) {
	input = strings.TrimSpace(input)
	if !strings.Contains(input, "://") {
		input = "https://" + input
	}
	u, e := url.Parse(input)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("invalid target")
	}
	h, e := idna.Lookup.ToASCII(strings.TrimSuffix(strings.ToLower(u.Hostname()), "."))
	if e != nil || len(h) > 253 {
		return "", errors.New("invalid target")
	}
	return h, nil
}
func (d *Detector) get(ctx context.Context, u string, out any) error {
	req, e := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e != nil {
		return errors.New("invalid endpoint")
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	resp, e := d.do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("provider rejected query")
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if e != nil {
		return e
	}
	if len(raw) > 2<<20 {
		return errors.New("invalid provider response")
	}
	if json.Unmarshal(raw, out) != nil {
		return errors.New("invalid provider response")
	}
	return nil
}
func (d *Detector) authority(ctx context.Context, tld string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Since(d.bootstrapAt) > 24*time.Hour {
		var b struct {
			Services []json.RawMessage `json:"services"`
		}
		if e := d.get(ctx, d.bootstrapURL, &b); e != nil {
			return "", e
		}
		m := map[string]string{}
		for _, s := range b.Services {
			var pair [][]string
			if json.Unmarshal(s, &pair) != nil || len(pair) != 2 {
				continue
			}
			for _, endpoint := range pair[1] {
				u, e := url.Parse(endpoint)
				if e != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" {
					continue
				}
				for _, suffix := range pair[0] {
					m[strings.ToLower(suffix)] = strings.TrimRight(endpoint, "/") + "/"
				}
				break
			}
		}
		d.bootstrap = m
		d.bootstrapAt = time.Now()
	}
	endpoint := d.bootstrap[tld]
	if endpoint == "" {
		return "", errors.New("RDAP not supported")
	}
	return endpoint, nil
}
func (d *Detector) Domain(ctx context.Context, input string) (DomainResult, error) {
	h, e := host(input)
	if e != nil {
		return DomainResult{}, e
	}
	name, e := publicsuffix.EffectiveTLDPlusOne(h)
	if e != nil {
		return DomainResult{}, errors.New("invalid domain")
	}
	parts := strings.Split(name, ".")
	endpoint, e := d.authority(ctx, parts[len(parts)-1])
	if e != nil {
		return DomainResult{}, e
	}
	var record struct {
		LDHName string `json:"ldhName"`
		Events  []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if e = d.get(ctx, endpoint+"domain/"+url.PathEscape(name), &record); e != nil {
		return DomainResult{}, e
	}
	if record.LDHName != "" && !strings.EqualFold(record.LDHName, name) {
		return DomainResult{}, errors.New("RDAP target mismatch")
	}
	result := DomainResult{Name: name, Authority: endpoint}
	for _, event := range record.Events {
		at, e := time.Parse(time.RFC3339Nano, event.Date)
		if e != nil {
			continue
		}
		date := at.UTC().Format("2006-01-02")
		switch event.Action {
		case "registration":
			result.RegisteredOn = &date
		case "expiration":
			instant := at.UTC().Format("2006-01-02T15:04:05.000000000Z")
			result.ExpiresOn = &instant
		}
	}
	return result, nil
}
func (d *Detector) SSL(ctx context.Context, input string, port int, protocol string) (SSLResult, error) {
	h, e := host(input)
	if e != nil {
		return SSLResult{}, e
	}
	if port == 0 {
		port = 443
	}
	if port < 1 || port > 65535 {
		return SSLResult{}, errors.New("invalid port")
	}
	if protocol == "" {
		protocol = "tls"
	}
	if protocol != "tls" && protocol != "smtp_starttls" {
		return SSLResult{}, errors.New("invalid protocol")
	}
	conn, e := d.dial(ctx, "tcp", net.JoinHostPort(h, strconv.Itoa(port)))
	if e != nil {
		return SSLResult{}, e
	}
	defer conn.Close()
	deadline := time.Now().Add(15 * time.Second)
	if at, ok := ctx.Deadline(); ok && at.Before(deadline) {
		deadline = at
	}
	conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	config := &tls.Config{ServerName: h, MinVersion: tls.VersionTLS12, RootCAs: d.roots}
	var state tls.ConnectionState
	if protocol == "smtp_starttls" {
		client, e := smtp.NewClient(conn, h)
		if e != nil {
			return SSLResult{}, e
		}
		defer client.Close()
		if e = client.StartTLS(config); e != nil {
			return SSLResult{}, e
		}
		var ok bool
		state, ok = client.TLSConnectionState()
		if !ok {
			return SSLResult{}, errors.New("STARTTLS unavailable")
		}
	} else {
		secure := tls.Client(conn, config)
		if e = secure.HandshakeContext(ctx); e != nil {
			return SSLResult{}, e
		}
		state = secure.ConnectionState()
	}
	if len(state.PeerCertificates) == 0 || len(state.VerifiedChains) == 0 {
		return SSLResult{}, errors.New("certificate not verified")
	}
	cert := state.PeerCertificates[0]
	return SSLResult{Host: h, Port: port, Protocol: protocol, NotBefore: cert.NotBefore.UTC().Format(time.RFC3339Nano), NotAfter: cert.NotAfter.UTC().Format(time.RFC3339Nano), Issuer: cert.Issuer.String(), Subject: cert.Subject.String(), DNSNames: cert.DNSNames}, nil
}
func (d *Detector) DNS(ctx context.Context, input string) (DNSResult, error) {
	h, e := host(input)
	if e != nil {
		return DNSResult{}, e
	}
	r := DNSResult{Host: h, A: []string{}, AAAA: []string{}, MX: []string{}, NS: []string{}, TXT: []string{}}
	ips, e := d.resolver.LookupIPAddr(ctx, h)
	if e != nil {
		return r, e
	}
	for _, ip := range ips {
		if ip.IP.To4() != nil {
			r.A = append(r.A, ip.IP.String())
		} else {
			r.AAAA = append(r.AAAA, ip.IP.String())
		}
	}
	mx, _ := d.resolver.LookupMX(ctx, h)
	for _, v := range mx {
		r.MX = append(r.MX, v.Host)
	}
	ns, _ := d.resolver.LookupNS(ctx, h)
	for _, v := range ns {
		r.NS = append(r.NS, v.Host)
	}
	if txt, e := d.resolver.LookupTXT(ctx, h); e == nil {
		r.TXT = txt
	}
	return r, nil
}

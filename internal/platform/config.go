package platform

import (
	"fmt"
	"github.com/mengdebiao/infra-expiry/internal/audit"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

type Config struct {
	DataDir, Address, PublicOrigin, OperatorUsername, OperatorPassword, Version, BusinessTimezone string
	CookieSecure, AllowPrivateNetworks                                                            bool
	JobsWorkers, JobsMaxPending                                                                   int
	DNSProxyURL                                                                                   string
	TrustedProxies                                                                                string
}

func (c Config) Validate() (Config, error) {
	if err := audit.ValidateTrustedProxies(c.TrustedProxies); err != nil {
		return c, err
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	if c.Address == "" {
		c.Address = "127.0.0.1:8081"
	}
	if c.PublicOrigin == "" {
		c.PublicOrigin = "http://127.0.0.1:8081"
	}
	if c.Version == "" {
		c.Version = "dev"
	}
	if c.BusinessTimezone == "" {
		c.BusinessTimezone = "Asia/Shanghai"
	}
	if c.JobsWorkers == 0 {
		c.JobsWorkers = 2
	}
	if c.JobsMaxPending == 0 {
		c.JobsMaxPending = 100
	}
	if c.JobsWorkers < 1 || c.JobsWorkers > 32 || c.JobsMaxPending < 1 || c.JobsMaxPending > 10000 {
		return c, fmt.Errorf("invalid jobs configuration")
	}
	if _, e := c.BusinessLocation(); e != nil {
		return c, e
	}
	if c.DNSProxyURL != "" {
		p, e := url.Parse(c.DNSProxyURL)
		if e != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Hostname() == "" || p.User != nil || (p.Path != "" && p.Path != "/") || p.RawQuery != "" || p.Fragment != "" {
			return c, fmt.Errorf("DNS_PROXY_URL must be an HTTP(S) proxy origin without credentials")
		}
	}
	u, e := url.Parse(c.PublicOrigin)
	if e != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return c, fmt.Errorf("PUBLIC_ORIGIN must be an http(s) origin")
	}
	c.PublicOrigin = u.Scheme + "://" + u.Host
	c.CookieSecure = u.Scheme == "https"
	return c, nil
}
func (c Config) BusinessLocation() (*time.Location, error) {
	n := c.BusinessTimezone
	if n == "" {
		n = "Asia/Shanghai"
	}
	if n == "Local" || strings.Contains(n, "..") || strings.HasPrefix(n, "/") {
		return nil, fmt.Errorf("invalid BUSINESS_TIMEZONE")
	}
	location, err := time.LoadLocation(n)
	if err != nil {
		return nil, fmt.Errorf("invalid BUSINESS_TIMEZONE")
	}
	return location, nil
}
func FromEnv(version string) (Config, error) {
	c := Config{DataDir: os.Getenv("DATA_DIR"), Address: os.Getenv("ADDRESS"), PublicOrigin: os.Getenv("PUBLIC_ORIGIN"), OperatorUsername: os.Getenv("OPERATOR_USERNAME"), OperatorPassword: os.Getenv("OPERATOR_PASSWORD"), BusinessTimezone: os.Getenv("BUSINESS_TIMEZONE"), Version: version, DNSProxyURL: os.Getenv("DNS_PROXY_URL"), TrustedProxies: os.Getenv("TRUSTED_PROXIES")}
	for _, p := range []struct {
		n string
		v *bool
	}{{"ALLOW_PRIVATE_NETWORKS", &c.AllowPrivateNetworks}} {
		if x := os.Getenv(p.n); x != "" {
			b, e := strconv.ParseBool(x)
			if e != nil {
				return c, fmt.Errorf("invalid %s", p.n)
			}
			*p.v = b
		}
	}
	for _, p := range []struct {
		n string
		v *int
	}{{"JOBS_WORKERS", &c.JobsWorkers}, {"JOBS_MAX_PENDING", &c.JobsMaxPending}} {
		if x := os.Getenv(p.n); x != "" {
			v, e := strconv.Atoi(x)
			if e != nil || v < 1 {
				return c, fmt.Errorf("invalid %s", p.n)
			}
			*p.v = v
		}
	}
	return c.Validate()
}

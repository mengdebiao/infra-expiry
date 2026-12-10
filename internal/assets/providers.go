package assets

import (
	"net/url"
	"unicode"
)

type ProviderPreset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}
type ProviderPresets struct {
	Domains []ProviderPreset `json:"domains"`
	Servers []ProviderPreset `json:"servers"`
}

// Nonempty URLs are linked from official management documentation:
// https://help.aliyun.com/en/dws/user-guide/query-the-basic-information-of-a-domain-name
// https://help.aliyun.com/zh/ecs/user-guide/start-an-instance
// https://aws.amazon.com/console/
// An unverified platform remains selectable without a guessed navigation URL.
var providerPresets = ProviderPresets{
	Domains: []ProviderPreset{
		{"阿里云", "https://dc.console.aliyun.com/"}, {"腾讯云", ""}, {"华为云", ""},
		{"Namecheap", ""}, {"GoDaddy", ""}, {"Cloudflare", ""}, {"Porkbun", ""}, {"Namesilo", ""}, {"Dynadot", ""}, {"AWS", "https://console.aws.amazon.com/"},
	},
	Servers: []ProviderPreset{
		{"阿里云", "https://ecs.console.aliyun.com/server/region"}, {"腾讯云", ""}, {"华为云", ""}, {"百度智能云", ""}, {"AWS", "https://console.aws.amazon.com/"}, {"Google Cloud", ""},
		{"Microsoft Azure", ""}, {"Oracle Cloud", ""}, {"Hetzner", ""}, {"OVHcloud", ""}, {"Vultr", ""}, {"DigitalOcean", ""}, {"Linode", ""},
		{"Contabo", ""}, {"RackNerd", ""}, {"搬瓦工", ""}, {"雨云", ""},
	},
}

func validManagementURL(value string) bool {
	if len(value) > 2048 {
		return false
	}
	if value == "" {
		return true
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	u, e := url.Parse(value)
	return e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}

func effectiveManagementURL(table, provider, custom string) string {
	if custom != "" {
		return custom
	}
	entries := providerPresets.Domains
	if table == "servers" {
		entries = providerPresets.Servers
	}
	for _, entry := range entries {
		if entry.Name == provider {
			return entry.URL
		}
	}
	return ""
}

package assets

import (
	"fmt"
	"strings"
)

func choice(x any, values ...string) bool {
	s, ok := x.(string)
	if !ok {
		return false
	}
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}
func validateConfiguration(input map[string]any) (map[string]any, error) {
	v := map[string]any{"cpu_count": nil, "cpu_kind": "unknown", "memory_size": nil, "memory_unit": "GiB", "disks": []any{}, "bandwidth_size": nil, "bandwidth_unit": "Mbps", "bandwidth_kind": "unknown", "traffic_mode": "unknown", "traffic_size": nil, "traffic_unit": "GiB", "notes": ""}
	for k, x := range input {
		if _, ok := v[k]; !ok {
			return nil, bad("Unknown configuration field: " + k)
		}
		v[k] = x
	}
	if x := v["cpu_count"]; x != nil {
		n, ok := number(x)
		if !ok || n < 1 || n > 4096 {
			return nil, bad("cpu_count must be 1..4096 or null")
		}
		v["cpu_count"] = n
	}
	if !choice(v["cpu_kind"], "vcpu", "physical", "unknown") || !choice(v["bandwidth_kind"], "shared", "dedicated", "peak", "unknown") || !choice(v["bandwidth_unit"], "Mbps", "Gbps") || !choice(v["traffic_mode"], "limited", "unlimited", "unknown") {
		return nil, bad("Invalid configuration choice")
	}
	for _, f := range []string{"memory_unit", "traffic_unit"} {
		if !choice(v[f], "MB", "GB", "TB", "MiB", "GiB", "TiB") {
			return nil, bad("Invalid capacity unit")
		}
	}
	for _, f := range []string{"memory_size", "bandwidth_size", "traffic_size"} {
		if x := v[f]; x != nil {
			s, ok := text(x)
			if !ok || len(s) > 40 || !decimal.MatchString(s) || strings.Trim(s, "0.") == "" {
				return nil, bad(f + " must be a positive decimal string or null")
			}
		}
	}
	if v["traffic_mode"] != "limited" {
		v["traffic_size"] = nil
	}
	notes, ok := text(v["notes"])
	if !ok || len(notes) > 10000 {
		return nil, bad("Invalid configuration notes")
	}
	v["notes"] = strings.TrimSpace(notes)
	disks, ok := v["disks"].([]any)
	if !ok || len(disks) > 16 {
		return nil, bad("disks must be an array of at most 16 disks")
	}
	normalized := []any{}
	for _, item := range disks {
		d, ok := item.(map[string]any)
		if !ok {
			return nil, bad("Invalid disk")
		}
		n := map[string]any{"size": nil, "unit": "GiB", "type": "unknown"}
		for k, x := range d {
			if _, ok := n[k]; !ok {
				return nil, bad("Unknown disk field: " + k)
			}
			n[k] = x
		}
		if !choice(n["unit"], "MB", "GB", "TB", "MiB", "GiB", "TiB") || !choice(n["type"], "hdd", "ssd", "nvme", "unknown") {
			return nil, bad("Invalid disk type or unit")
		}
		if x := n["size"]; x != nil {
			s, ok := text(x)
			if !ok || len(s) > 40 || !decimal.MatchString(s) || strings.Trim(s, "0.") == "" {
				return nil, bad("Disk size must be positive decimal text or null")
			}
		}
		normalized = append(normalized, n)
	}
	v["disks"] = normalized
	return v, nil
}
func configurationSummary(v map[string]any) string {
	items := []string{}
	if n, ok := number(v["cpu_count"]); ok {
		items = append(items, fmt.Sprintf("%d %s", n, v["cpu_kind"]))
	}
	if s, ok := text(v["memory_size"]); ok {
		items = append(items, s+" "+fmt.Sprint(v["memory_unit"])+" memory")
	}
	if disks, ok := v["disks"].([]any); ok {
		for _, x := range disks {
			d, ok := x.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := text(d["size"]); ok {
				items = append(items, s+" "+fmt.Sprint(d["unit"])+" "+fmt.Sprint(d["type"]))
			}
		}
	}
	if s, ok := text(v["bandwidth_size"]); ok {
		items = append(items, s+" "+fmt.Sprint(v["bandwidth_unit"]))
	}
	if v["traffic_mode"] == "unlimited" {
		items = append(items, "unlimited traffic")
	} else if s, ok := text(v["traffic_size"]); ok {
		items = append(items, s+" "+fmt.Sprint(v["traffic_unit"])+"/month")
	}
	return strings.Join(items, " · ")
}

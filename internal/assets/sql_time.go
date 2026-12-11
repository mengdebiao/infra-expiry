package assets

import (
	"database/sql/driver"
	"fmt"
	"modernc.org/sqlite"
	"sync"
	"time"
)

const maxCivilLocations = 32

// SQL functions are registered for all driver connections, so their timezone
// cache is shared and synchronized. Retain only successfully loaded immutable
// locations; uncached zones still use the complete IANA lookup path.
type civilLocationCache struct {
	mu        sync.RWMutex
	locations map[string]*time.Location
}

var civilLocations civilLocationCache

func (c *civilLocationCache) load(zone string) (*time.Location, error) {
	// UTC already has a shared location. Local can be reassigned by the host,
	// so keep time.LoadLocation's behavior instead of retaining that pointer.
	if zone == "UTC" || zone == "" || zone == "Local" {
		return time.LoadLocation(zone)
	}
	c.mu.RLock()
	loc := c.locations[zone]
	c.mu.RUnlock()
	if loc != nil {
		return loc, nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing := c.locations[zone]; existing != nil {
		return existing, nil
	}
	if len(c.locations) < maxCivilLocations {
		if c.locations == nil {
			c.locations = make(map[string]*time.Location)
		}
		c.locations[zone] = loc
	}
	return loc, nil
}

// These pure SQL functions accept the timezone and comparison instant explicitly.
// Every connection can filter civil dates using IANA rules without relying on host TZ.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("infra_expiry_civil_date", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if args[0] == nil {
			return nil, nil
		}
		value, ok := args[0].(string)
		zone, zok := args[1].(string)
		if !ok || !zok {
			return nil, fmt.Errorf("invalid timestamp arguments")
		}
		instant, e := time.Parse(time.RFC3339Nano, value)
		if e != nil {
			return nil, e
		}
		loc, e := civilLocations.load(zone)
		if e != nil {
			return nil, e
		}
		return instant.In(loc).Format("2006-01-02"), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("infra_expiry_instant_expired", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if args[0] == nil {
			return nil, nil
		}
		value, ok := args[0].(string)
		current, cok := args[1].(string)
		if !ok || !cok {
			return nil, fmt.Errorf("invalid timestamp arguments")
		}
		instant, e := time.Parse(time.RFC3339Nano, value)
		if e != nil {
			return nil, e
		}
		at, e := time.Parse(time.RFC3339Nano, current)
		if e != nil {
			return nil, e
		}
		if !instant.After(at) {
			return int64(1), nil
		}
		return int64(0), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("infra_expiry_instant_order", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if args[0] == nil {
			return nil, nil
		}
		value, ok := args[0].(string)
		if !ok {
			return nil, fmt.Errorf("invalid timestamp")
		}
		instant, e := time.Parse(time.RFC3339Nano, value)
		if e != nil {
			return nil, e
		}
		return instant.UTC().Format("2006-01-02T15:04:05.000000000Z"), nil
	})
}
func (s *Service) expiryArgs(table string) []any { return s.expiryArgsAt(table, time.Now()) }
func (s *Service) expiryArgsAt(table string, at time.Time) []any {
	today := at.In(s.loc).Format("2006-01-02")
	if table == "ssl_monitors" {
		return []any{s.loc.String(), today, at.UTC().Format(time.RFC3339Nano)}
	}
	return []any{at.UTC().Format(time.RFC3339Nano), s.loc.String(), today, at.UTC().Format(time.RFC3339Nano)}
}

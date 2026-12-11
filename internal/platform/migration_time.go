package platform

import (
	"database/sql/driver"
	"fmt"
	"time"

	"modernc.org/sqlite"
)

// Only versioned SQL migrations interpret old date-only expiry values.
// Ordinary requests and jobs use RFC3339 instants exclusively.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("infra_expiry_upgrade_instant", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if args[0] == nil {
			return nil, nil
		}
		value, ok := args[0].(string)
		zone, zok := args[1].(string)
		if !ok || !zok {
			return nil, fmt.Errorf("invalid expiry migration arguments")
		}
		var at time.Time
		var err error
		if len(value) == 10 {
			loc, e := time.LoadLocation(zone)
			if e != nil {
				return nil, e
			}
			at, err = time.ParseInLocation("2006-01-02 15:04:05", value+" 23:59:59", loc)
		} else {
			at, err = time.Parse(time.RFC3339Nano, value)
		}
		if err != nil {
			return nil, err
		}
		return at.UTC().Format("2006-01-02T15:04:05.000000000Z"), nil
	})
}

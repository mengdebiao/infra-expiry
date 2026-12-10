package assets

import (
	"context"
	"database/sql"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"net/url"
	"strings"
	"time"
)

type queryKey struct{}

func query(ctx context.Context) url.Values {
	v, _ := ctx.Value(queryKey{}).(url.Values)
	if v == nil {
		return url.Values{}
	}
	return v
}

type input struct {
	ID   int64 `path:"id" minimum:"1"`
	Body map[string]any
}
type bodyInput struct{ Body map[string]any }
type idInput struct {
	ID int64 `path:"id" minimum:"1"`
}
type output struct {
	Body struct {
		Data any `json:"data"`
	}
}

func result(v any) *output { o := &output{}; o.Body.Data = v; return o }
func Register(api huma.API, db *sql.DB, loc *time.Location) {
	s := New(db, loc)
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		req, _ := humachi.Unwrap(ctx)
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), queryKey{}, req.URL.Query())))
	})
	huma.Register(api, huma.Operation{OperationID: "provider-presets", Method: "GET", Path: "/api/v1/provider-presets"}, func(ctx context.Context, _ *struct{}) (*output, error) { return result(providerPresets), nil })
	for _, table := range []string{"groups", "domains", "ssl_monitors", "servers"} {
		table := table
		path := "/api/v1/" + strings.ReplaceAll(table, "_", "-")
		huma.Register(api, huma.Operation{OperationID: table + "-list", Method: "GET", Path: path}, func(ctx context.Context, _ *struct{}) (*output, error) {
			o, e := options(query(ctx), table)
			if e != nil {
				return nil, e
			}
			v, e := s.list(ctx, table, o, 0)
			if e != nil {
				return nil, e
			}
			return result(v), nil
		})
		huma.Register(api, huma.Operation{OperationID: table + "-create", Method: "POST", Path: path, DefaultStatus: 201}, func(ctx context.Context, in *bodyInput) (*output, error) {
			v, e := s.Save(ctx, table, 0, in.Body)
			if e != nil {
				return nil, e
			}
			return result(v), nil
		})
		huma.Register(api, huma.Operation{OperationID: table + "-get", Method: "GET", Path: path + "/{id}"}, func(ctx context.Context, in *idInput) (*output, error) {
			v, e := s.Read(ctx, table, in.ID)
			if e != nil {
				return nil, e
			}
			return result(v), nil
		})
		huma.Register(api, huma.Operation{OperationID: table + "-update", Method: "PATCH", Path: path + "/{id}"}, func(ctx context.Context, in *input) (*output, error) {
			v, e := s.Save(ctx, table, in.ID, in.Body)
			if e != nil {
				return nil, e
			}
			return result(v), nil
		})
		huma.Register(api, huma.Operation{OperationID: table + "-delete", Method: "DELETE", Path: path + "/{id}"}, func(ctx context.Context, in *idInput) (*output, error) {
			if e := s.Batch(ctx, table, []int64{in.ID}, nil); e != nil {
				return nil, e
			}
			return result(map[string]any{"ok": true}), nil
		})
		huma.Register(api, huma.Operation{OperationID: table + "-batch-delete", Method: "POST", Path: path + "/batch-delete"}, func(ctx context.Context, in *bodyInput) (*output, error) {
			ids, changes, e := parseBatch(in.Body, false)
			if e != nil {
				return nil, e
			}
			if e = s.Batch(ctx, table, ids, changes); e != nil {
				return nil, e
			}
			return result(map[string]any{"ok": true}), nil
		})
		if table == "domains" || table == "ssl_monitors" {
			huma.Register(api, huma.Operation{OperationID: table + "-batch-update", Method: "POST", Path: path + "/batch-update"}, func(ctx context.Context, in *bodyInput) (*output, error) {
				ids, changes, e := parseBatch(in.Body, true)
				if e != nil {
					return nil, e
				}
				if e = s.Batch(ctx, table, ids, changes); e != nil {
					return nil, e
				}
				return result(map[string]any{"ok": true}), nil
			})
		}
	}
	huma.Register(api, huma.Operation{OperationID: "preferences-get", Method: "GET", Path: "/api/v1/settings/preferences"}, func(ctx context.Context, _ *struct{}) (*output, error) {
		v, e := s.Preferences(ctx)
		if e != nil {
			return nil, e
		}
		return result(v), nil
	})
	huma.Register(api, huma.Operation{OperationID: "preferences-update", Method: "PATCH", Path: "/api/v1/settings/preferences"}, func(ctx context.Context, in *bodyInput) (*output, error) {
		v, e := s.SetPreferences(ctx, in.Body)
		if e != nil {
			return nil, e
		}
		return result(v), nil
	})
	huma.Register(api, huma.Operation{OperationID: "dashboard", Method: "GET", Path: "/api/v1/dashboard"}, func(ctx context.Context, _ *struct{}) (*output, error) {
		v, e := s.Dashboard(ctx)
		if e != nil {
			return nil, e
		}
		return result(v), nil
	})
	huma.Register(api, huma.Operation{OperationID: "events-list", Method: "GET", Path: "/api/v1/events"}, func(ctx context.Context, _ *struct{}) (*output, error) {
		o, e := options(query(ctx), "events")
		if e != nil {
			return nil, e
		}
		v, e := s.list(ctx, "events", o, 0)
		if e != nil {
			return nil, e
		}
		return result(v), nil
	})
	for _, table := range []string{"domains", "servers"} {
		table := table
		path := "/api/v1/" + table + "/{id}"
		huma.Register(api, huma.Operation{OperationID: table + "-management", Method: "POST", Path: path + "/management"}, func(ctx context.Context, in *input) (*output, error) {
			v, e := s.Manage(ctx, table, in.ID, in.Body)
			return result(v), e
		})
		ht, _ := renewalTable(table)
		huma.Register(api, huma.Operation{OperationID: table + "-renewals-list", Method: "GET", Path: path + "/renewals"}, func(ctx context.Context, in *idInput) (*output, error) {
			if _, e := s.Read(ctx, table, in.ID); e != nil {
				return nil, e
			}
			o, e := options(query(ctx), ht)
			if e != nil {
				return nil, e
			}
			if query(ctx).Get("sort") == "" {
				o.sort = "created_at"
			}
			v, e := s.list(ctx, ht, o, in.ID)
			return result(v), e
		})
		huma.Register(api, huma.Operation{OperationID: table + "-renewals-create", Method: "POST", Path: path + "/renewals", DefaultStatus: 201}, func(ctx context.Context, in *input) (*output, error) {
			v, e := s.CreateRenewal(ctx, table, in.ID, in.Body)
			return result(v), e
		})
		huma.Register(api, huma.Operation{OperationID: table + "-renewals-update", Method: "PATCH", Path: path + "/renewals/{renewal_id}"}, func(ctx context.Context, in *renewalInput) (*output, error) {
			v, e := s.ChangeRenewal(ctx, table, in.ID, in.RenewalID, in.Body, false)
			return result(v), e
		})
		huma.Register(api, huma.Operation{OperationID: table + "-renewals-delete", Method: "DELETE", Path: path + "/renewals/{renewal_id}"}, func(ctx context.Context, in *renewalIDInput) (*output, error) {
			v, e := s.ChangeRenewal(ctx, table, in.ID, in.RenewalID, nil, true)
			return result(v), e
		})

		huma.Register(api, huma.Operation{OperationID: table + "-expiry-correction", Method: "POST", Path: path + "/expiry-correction"}, func(ctx context.Context, in *input) (*output, error) {
			v, e := s.CorrectExpiry(ctx, table, in.ID, in.Body)
			return result(v), e
		})
	}

}
func parseBatch(body map[string]any, update bool) ([]int64, map[string]any, error) {
	raw, ok := body["ids"].([]any)
	if !ok {
		return nil, nil, bad("ids must be an array")
	}
	ids := make([]int64, 0, len(raw))
	for _, v := range raw {
		n, ok := number(v)
		if !ok {
			return nil, nil, bad("ids must be integers")
		}
		ids = append(ids, n)
	}
	var changes map[string]any
	if update {
		changes = map[string]any{}
	}
	for k, v := range body {
		if k == "ids" {
			continue
		}
		if !update {
			return nil, nil, bad("Unknown field: " + k)
		}
		changes[k] = v
	}
	if update && len(changes) == 0 {
		return nil, nil, bad("At least one batch change is required")
	}
	return ids, changes, nil
}
func PruneEvents(ctx context.Context, db *sql.DB, at time.Time) error {
	_, err := db.ExecContext(ctx, "DELETE FROM events WHERE julianday(created_at)<julianday(?)", at.UTC().Add(-30*24*time.Hour).Format(time.RFC3339Nano))
	return err
}

type renewalInput struct {
	ID        int64 `path:"id" minimum:"1"`
	RenewalID int64 `path:"renewal_id" minimum:"1"`
	Body      map[string]any
}

type renewalIDInput struct {
	ID        int64 `path:"id" minimum:"1"`
	RenewalID int64 `path:"renewal_id" minimum:"1"`
}

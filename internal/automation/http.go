package automation

import (
	"context"
	"database/sql"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type output struct {
	Body struct {
		Data any `json:"data"`
	}
}

func result(v any) *output { o := &output{}; o.Body.Data = v; return o }

type bodyInput struct{ Body map[string]any }
type idInput struct {
	ID   int64 `path:"id" minimum:"1"`
	Body map[string]any
}
type getInput struct {
	ID int64 `path:"id" minimum:"1"`
}
type queryKey struct{}

func query(ctx context.Context) url.Values { v, _ := ctx.Value(queryKey{}).(url.Values); return v }
func empty(m map[string]any) error {
	if len(m) != 0 {
		return huma.Error400BadRequest("this operation accepts an empty object")
	}
	return nil
}
func ids(body map[string]any) ([]int64, error) {
	if len(body) != 1 {
		return nil, huma.Error400BadRequest("only ids is accepted")
	}
	v, ok := body["ids"].([]any)
	if !ok {
		return nil, huma.Error400BadRequest("ids must be an array")
	}
	out := []int64{}
	for _, item := range v {
		n, ok := item.(float64)
		if !ok || n < 1 || n != float64(int64(n)) {
			return nil, huma.Error400BadRequest("ids must be positive integers")
		}
		out = append(out, int64(n))
	}
	return out, nil
}
func Register(api huma.API, s *Service) {
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		r, _ := humachi.Unwrap(ctx)
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), queryKey{}, r.URL.Query())))
	})
	for _, item := range []struct{ path, kind string }{{"domains", "domain.check"}, {"ssl-monitors", "ssl.check"}} {
		path, kind := item.path, item.kind
		huma.Register(api, huma.Operation{OperationID: kind + "-one", Method: "POST", Path: "/api/v1/" + path + "/{id}/check"}, func(ctx context.Context, in *idInput) (*output, error) {
			if e := empty(in.Body); e != nil {
				return nil, e
			}
			jobs, e := s.EnqueueChecks(ctx, kind, []int64{in.ID})
			if e != nil {
				return nil, e
			}
			return result(map[string]any{"jobs": jobs}), nil
		})
		huma.Register(api, huma.Operation{OperationID: kind + "-batch", Method: "POST", Path: "/api/v1/" + path + "/check"}, func(ctx context.Context, in *bodyInput) (*output, error) {
			ids, e := ids(in.Body)
			if e != nil {
				return nil, e
			}
			jobs, e := s.EnqueueChecks(ctx, kind, ids)
			if e != nil {
				return nil, e
			}
			return result(map[string]any{"jobs": jobs}), nil
		})
	}
	huma.Register(api, huma.Operation{OperationID: "jobs-get", Method: "GET", Path: "/api/v1/jobs/{id}"}, func(ctx context.Context, in *getInput) (*output, error) {
		j, e := s.GetJob(ctx, in.ID)
		if e != nil {
			return nil, e
		}
		return result(j), nil
	})
	huma.Register(api, huma.Operation{OperationID: "jobs-cancel", Method: "POST", Path: "/api/v1/jobs/{id}/cancel"}, func(ctx context.Context, in *idInput) (*output, error) {
		if e := empty(in.Body); e != nil {
			return nil, e
		}
		if e := s.Cancel(ctx, in.ID); e != nil {
			return nil, e
		}
		return result(map[string]bool{"ok": true}), nil
	})
	huma.Register(api, huma.Operation{OperationID: "notification-settings-get", Method: "GET", Path: "/api/v1/settings/notifications"}, func(ctx context.Context, _ *struct{}) (*output, error) {
		c, e := s.NotificationSettings(ctx)
		if e != nil {
			return nil, e
		}
		return result(c), nil
	})
	huma.Register(api, huma.Operation{OperationID: "notification-settings-update", Method: "PATCH", Path: "/api/v1/settings/notifications"}, func(ctx context.Context, in *bodyInput) (*output, error) {
		c, e := s.ConfigureNotifications(ctx, in.Body)
		if e != nil {
			return nil, e
		}
		return result(c), nil
	})
	huma.Register(api, huma.Operation{OperationID: "notification-test", Method: "POST", Path: "/api/v1/notifications/test"}, func(ctx context.Context, in *bodyInput) (*output, error) {
		if e := empty(in.Body); e != nil {
			return nil, e
		}
		jobs, e := s.EnqueueTest(ctx)
		if e != nil {
			return nil, e
		}
		return result(map[string]any{"jobs": jobs}), nil
	})
	huma.Register(api, huma.Operation{OperationID: "notification-retry", Method: "POST", Path: "/api/v1/notifications/deliveries/{id}/retry"}, func(ctx context.Context, in *idInput) (*output, error) {
		if e := empty(in.Body); e != nil {
			return nil, e
		}
		jobs, e := s.RetryDelivery(ctx, in.ID)
		if e != nil {
			return nil, e
		}
		return result(map[string]any{"jobs": jobs}), nil
	})
	huma.Register(api, huma.Operation{OperationID: "automation-settings-get", Method: "GET", Path: "/api/v1/settings/automation"}, func(ctx context.Context, _ *struct{}) (*output, error) {
		c, e := s.AutomationSettings(ctx)
		if e != nil {
			return nil, e
		}
		return result(c), nil
	})
	for _, table := range []string{"jobs", "notification_deliveries"} {
		table := table
		path := "/api/v1/jobs"
		if table == "notification_deliveries" {
			path = "/api/v1/notifications/deliveries"
		}
		huma.Register(api, huma.Operation{OperationID: table + "-list", Method: "GET", Path: path}, func(ctx context.Context, _ *struct{}) (*output, error) {
			p, e := s.list(ctx, table, query(ctx))
			if e != nil {
				return nil, e
			}
			return result(p), nil
		})
	}
	for _, kind := range []string{"domain", "ssl", "dns"} {
		kind := kind
		huma.Register(api, huma.Operation{OperationID: "tool-" + kind, Method: "POST", Path: "/api/v1/tools/" + kind}, func(ctx context.Context, in *bodyInput) (*output, error) {
			target, ok := in.Body["target"].(string)
			if !ok || len(target) > 2048 {
				return nil, huma.Error400BadRequest("target is required")
			}
			port := 443
			protocol := "tls"
			for k, v := range in.Body {
				switch k {
				case "target":
				case "port":
					n, ok := v.(float64)
					if kind != "ssl" || !ok || n < 1 || n > 65535 || n != float64(int(n)) {
						return nil, huma.Error400BadRequest("invalid port")
					}
					port = int(n)
				case "protocol":
					p, ok := v.(string)
					if kind != "ssl" || !ok || (p != "tls" && p != "smtp_starttls") {
						return nil, huma.Error400BadRequest("invalid protocol")
					}
					protocol = p
				default:
					return nil, huma.Error400BadRequest("unknown tool field")
				}
			}
			ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			var data any
			var e error
			switch kind {
			case "domain":
				data, e = s.detector.Domain(ctx, target)
			case "ssl":
				data, e = s.detector.SSL(ctx, target, port, protocol)
			case "dns":
				data, e = s.detector.DNS(ctx, target)
			}
			if e != nil {
				return nil, huma.Error502BadGateway("查询失败（" + safeCode(e) + "），请检查目标或稍后重试")
			}
			return result(data), nil
		})
	}
}
func (s *Service) list(ctx context.Context, table string, q url.Values) (map[string]any, error) {
	page, size := 1, 20
	where := "1=1"
	args := []any{}
	sort := "id"
	order := "DESC"
	for k, values := range q {
		if len(values) != 1 {
			return nil, huma.Error400BadRequest("duplicate query parameter")
		}
		v := values[0]
		switch k {
		case "page", "size":
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || k == "size" && n > 100 {
				return nil, huma.Error400BadRequest("invalid pagination")
			}
			if k == "page" {
				page = n
			} else {
				size = n
			}
		case "state":
			if v != "pending" && v != "running" && v != "succeeded" && v != "failed" && v != "cancelled" {
				return nil, huma.Error400BadRequest("invalid state")
			}
			where += " AND state=?"
			args = append(args, v)
		case "kind":
			if table != "jobs" || (v != "domain.check" && v != "ssl.check" && v != "notification.test" && v != "notification.reminder") {
				return nil, huma.Error400BadRequest("invalid kind")
			}
			where += " AND kind=?"
			args = append(args, v)
		case "sort":
			if v != "id" && v != "created_at" && v != "updated_at" {
				return nil, huma.Error400BadRequest("invalid sort")
			}
			sort = v
		case "order":
			v = strings.ToUpper(v)
			if v != "ASC" && v != "DESC" {
				return nil, huma.Error400BadRequest("invalid order")
			}
			order = v
		default:
			return nil, huma.Error400BadRequest("unknown query parameter")
		}
	}
	if page > 1000000 {
		return nil, huma.Error400BadRequest("page is too large")
	}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var total int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE "+where, args...).Scan(&total); e != nil {
		return nil, e
	}
	fields := "id"
	if table != "jobs" {
		fields = "id,state,attempt,error_code,job_id,created_at,updated_at"
	}
	rows, e := tx.QueryContext(ctx, "SELECT "+fields+" FROM "+table+" WHERE "+where+" ORDER BY "+sort+" "+order+",id "+order+" LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if e != nil {
		return nil, e
	}
	items := []any{}
	jobIDs := []int64{}
	for rows.Next() {
		if table == "jobs" {
			var id int64
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return nil, e
			}
			jobIDs = append(jobIDs, id)
		} else {
			var id, job int64
			var attempt int
			var state, created, updated string
			var code sql.NullString
			if e = rows.Scan(&id, &state, &attempt, &code, &job, &created, &updated); e != nil {
				rows.Close()
				return nil, e
			}
			sent := any(nil)
			if state == "succeeded" {
				sent = updated
			}
			items = append(items, map[string]any{"id": id, "state": state, "attempt": attempt, "error_code": nullable(code.String), "job_id": job, "created_at": created, "updated_at": updated, "sent_at": sent})
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	for _, id := range jobIDs {
		j, e := getJob(ctx, tx, id)
		if e != nil {
			return nil, e
		}
		items = append(items, j)
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	return map[string]any{"list": items, "total": total, "page": page, "size": size}, nil
}

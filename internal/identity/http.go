package identity

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

func Register(api huma.API, s *Service) {
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		req, _ := humachi.Unwrap(ctx)
		var principal session
		if cookie, e := req.Cookie(CookieName); e == nil {
			p, e := s.authenticate(ctx.Context(), cookie.Value)
			if e == nil {
				principal = p
				ctx = huma.WithContext(ctx, context.WithValue(ctx.Context(), sessionKey{}, p))
			} else if !errors.Is(e, sql.ErrNoRows) {
				huma.WriteErr(api, ctx, 500, "Authentication could not be completed")
				return
			}
		}
		public := req.Method == "POST" && req.URL.Path == "/api/v1/auth/login"
		if !public && principal.User.Username == "" {
			huma.WriteErr(api, ctx, 401, "Authentication required")
			return
		}
		write := req.Method != "GET" && req.Method != "HEAD" && req.Method != "OPTIONS"
		if write {
			if req.Header.Get("Origin") != s.cfg.PublicOrigin {
				huma.WriteErr(api, ctx, 403, "Request origin is not allowed")
				return
			}
			if !public && subtle.ConstantTimeCompare([]byte(req.Header.Get("X-CSRF-Token")), []byte(principal.CSRF)) != 1 {
				huma.WriteErr(api, ctx, 403, "CSRF token is invalid")
				return
			}
		}
		ctx.SetHeader("Cache-Control", "no-store")
		next(ctx)
	})
	huma.Register(api, huma.Operation{OperationID: "auth-login", Method: "POST", Path: "/api/v1/auth/login"}, func(ctx context.Context, in *loginInput) (*authOutput, error) {
		a, token, e := s.login(ctx, in.Body.Username, in.Body.Password)
		if e != nil {
			return nil, e
		}
		o := &authOutput{SetCookie: s.cookie(token, a.AbsoluteExpires)}
		o.Body.Data = a
		return o, nil
	})
	huma.Register(api, huma.Operation{OperationID: "auth-me", Method: "GET", Path: "/api/v1/auth/me"}, func(ctx context.Context, _ *struct{}) (*authOutput, error) {
		p, e := currentSession(ctx)
		if e != nil {
			return nil, e
		}
		o := &authOutput{}
		o.Body.Data = Auth{User: p.User, Expires: p.Expires, AbsoluteExpires: p.Created.Add(sessionAbsoluteTTL), CSRFToken: p.CSRF}
		return o, nil
	})
	huma.Register(api, huma.Operation{OperationID: "auth-activity", Method: "POST", Path: "/api/v1/auth/activity", Summary: "Record foreground user activity and renew the session"}, func(ctx context.Context, in *activityInput) (*authOutput, error) {
		a, e := s.recordActivity(ctx, in.Token)
		if e != nil {
			return nil, e
		}
		// The Cookie lasts until the absolute deadline. Idle expiry is enforced
		// server-side, so activity never rewrites another tab's login Cookie.
		o := &authOutput{}
		o.Body.Data = a
		return o, nil
	})
	huma.Register(api, huma.Operation{OperationID: "auth-password", Method: "POST", Path: "/api/v1/auth/password"}, func(ctx context.Context, in *passwordInput) (*okOutput, error) {
		if e := s.changePassword(ctx, in.Body.CurrentPassword, in.Body.NewPassword); e != nil {
			return nil, e
		}
		return success(s.clearCookie()), nil
	})
	huma.Register(api, huma.Operation{OperationID: "auth-logout", Method: "POST", Path: "/api/v1/auth/logout"}, func(ctx context.Context, _ *emptyInput) (*okOutput, error) {
		p, e := currentSession(ctx)
		if e != nil {
			return nil, e
		}
		tx, e := s.db.BeginTx(ctx, nil)
		if e != nil {
			return nil, internalError()
		}
		defer tx.Rollback()
		if _, e = tx.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash=?", p.Hash); e == nil {
			e = event(ctx, tx, "logout", "Signed out")
		}
		if e != nil || tx.Commit() != nil {
			return nil, internalError()
		}
		return success(s.clearCookie()), nil
	})
}

type loginInput struct {
	Body struct {
		Username string `json:"username" minLength:"1" maxLength:"64"`
		Password string `json:"password" minLength:"1" maxLength:"128"`
	}
}
type passwordInput struct {
	Body struct {
		CurrentPassword string `json:"current_password" minLength:"1" maxLength:"128"`
		NewPassword     string `json:"new_password" minLength:"12" maxLength:"128"`
	}
}
type emptyInput struct{ Body struct{} }
type activityInput struct {
	Token string `cookie:"infra_expiry_session"`
	Body  struct{}
}
type authOutput struct {
	SetCookie string `header:"Set-Cookie"`
	Body      struct {
		Data Auth `json:"data"`
	}
}
type okOutput struct {
	SetCookie string `header:"Set-Cookie"`
	Body      struct {
		Data struct {
			OK bool `json:"ok"`
		} `json:"data"`
	}
}

func success(cookie string) *okOutput {
	o := &okOutput{SetCookie: cookie}
	o.Body.Data.OK = true
	return o
}

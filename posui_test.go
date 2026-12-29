package posui

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	authapi "github.com/SORNISITH/auth-api"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

type fakeAuth struct{}

func (fakeAuth) CurrentUser(c *gin.Context) (authapi.User, bool) {
	id := c.GetHeader("X-User")
	return authapi.User{ID: id}, id != ""
}

func (fakeAuth) InjectUser() gin.HandlerFunc { return func(*gin.Context) {} }

func (f fakeAuth) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := f.CurrentUser(c); !ok {
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	}
}

func call(r *gin.Engine, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func open(t *testing.T) *sql.DB {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSale(t *testing.T) {
	r := gin.New()
	ref := ""
	m := New(Config{Router: r, Auth: fakeAuth{}, DB: open(t), Admin: func(*gin.Context) {},
		Products: func(context.Context) ([]Product, error) { return []Product{{"a", "<Tea>", 150}}, nil },
		Pay: func(_ context.Context, id string, _ int64, _ string) (string, error) {
			ref = id
			return "/khqr/1", nil
		}})
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	w := call(r, "POST", "/pos/sales", `{"method":"khqr","items":{"a":2}}`, "X-User", "ann")
	var out struct{ ID, URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 201 || out.URL != "/khqr/1" {
		t.Fatal(w.Code, w.Body.String())
	}
	path := "/pos/sales/" + out.ID
	if w = call(r, "GET", path, "", "X-User", "ann"); !strings.Contains(w.Body.String(), "NOT PAID") || strings.Contains(w.Body.String(), "<Tea>") {
		t.Fatal(w.Body.String())
	}
	if err := m.MarkPaid(context.Background(), ref, 300); err != nil {
		t.Fatal(err)
	}
	if w = call(r, "GET", path, "", "X-User", "ann"); strings.Contains(w.Body.String(), "NOT PAID") {
		t.Fatal("not marked")
	}
	if w = call(r, "GET", path, "", "X-User", "bob"); w.Code != 404 {
		t.Fatal("other cashier", w.Code)
	}
	if w = call(r, "POST", "/pos/sales", `{"method":"cash","items":{"zz":1}}`, "X-User", "ann"); w.Code != 400 {
		t.Fatal(w.Code)
	}
}

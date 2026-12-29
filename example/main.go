// Demo of pos-ui: go run ./example, then open http://127.0.0.1:8084
package main

import (
	"context"
	"database/sql"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	authapi "github.com/SORNISITH/auth-api"
	posui "github.com/SORNISITH/pos-ui"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// demoAuth [Private]: everyone is the user "demo", never use it in a real app.
type demoAuth struct{}

// CurrentUser [Private]: the demo user.
func (demoAuth) CurrentUser(*gin.Context) (authapi.User, bool) {
	return authapi.User{ID: "demo"}, true
}

// InjectUser [Private]: does nothing.
func (demoAuth) InjectUser() gin.HandlerFunc { return func(*gin.Context) {} }

// RequireAuth [Private]: lets everyone pass.
func (demoAuth) RequireAuth() gin.HandlerFunc { return func(*gin.Context) {} }

// check [Private]: stops the demo on a setup error.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	db, err := sql.Open("sqlite", ":memory:")
	check(err)
	db.SetMaxOpenConns(1)
	r := gin.Default()
	r.GET("/", func(c *gin.Context) { c.Redirect(http.StatusSeeOther, "/pos") })
	pos := posui.New(posui.Config{
		Router: r, Auth: demoAuth{}, DB: db, Shop: "Sok Shop", Admin: func(*gin.Context) {},
		Products: func(context.Context) ([]posui.Product, error) {
			return []posui.Product{{ID: "tea", Name: "Tea", Price: 150}, {ID: "coffee", Name: "Coffee", Price: 200}, {ID: "bread", Name: "Bread", Price: 75}}, nil
		},
		// A stand-in for khqr-api: a page with a button that confirms.
		Pay: func(_ context.Context, ref string, cents int64, back string) (string, error) {
			return "/demo-pay?" + url.Values{"ref": {ref}, "cents": {strconv.FormatInt(cents, 10)}, "back": {back}}.Encode(), nil
		},
	})
	check(pos.Init())
	pay := template.Must(template.New("pay").Parse(`<meta name="viewport" content="width=device-width"><h1>Demo payment</h1><p>No real money.</p><form method="post"><button>Confirm payment</button></form>`))
	r.GET("/demo-pay", func(c *gin.Context) {
		c.Header("Content-Type", "text/html; charset=utf-8")
		if err := pay.Execute(c.Writer, nil); err != nil {
			log.Print(err)
		}
	})
	r.POST("/demo-pay", func(c *gin.Context) {
		cents, err := strconv.ParseInt(c.Query("cents"), 10, 64)
		back := c.Query("back")
		if err != nil || !strings.HasPrefix(back, "/pos/") || pos.MarkPaid(c.Request.Context(), c.Query("ref"), cents) != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Redirect(http.StatusSeeOther, back)
	})
	check(r.Run("127.0.0.1:8084"))
}

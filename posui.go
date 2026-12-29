// Package posui:
//
//	pos := posui.New(posui.Config{Router: r, Auth: auth, DB: db.DB, Admin: admin, Products: products, Pay: payKHQR})
//	err := pos.Init()
//	err = pos.MarkPaid(ctx, payment.Ref, payment.Amount) // in khqrapi.Config.OnPaid
//
// Routes: /pos
package posui

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	authapi "github.com/SORNISITH/auth-api"
	dbtable "github.com/SORNISITH/db-table"
	"github.com/gin-gonic/gin"
)

//go:embed pos.html
var page string

//go:embed receipt.html
var receiptPage string

var receipt = template.Must(template.New("receipt").Funcs(template.FuncMap{
	"money": func(cents int64) string { return fmt.Sprintf("$%d.%02d", cents/100, cents%100) },
}).Parse(receiptPage))

// Product [Public]: one thing to sell, price in USD cents.
type Product struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Price int64  `json:"price"`
}

// Line [Public]: one product of a sale.
type Line struct {
	Name  string `json:"name"`
	Price int64  `json:"price"`
	Qty   int64  `json:"qty"`
	Total int64  `json:"total"`
}

// Sale [Public]: one sale of a cashier.
type Sale struct {
	ID        string `json:"id" db:"id,key,size=40"`
	UserID    string `json:"-" db:"user_id,size=191,index"`
	Lines     string `json:"-" db:"lines_json,size=8000"`
	Total     int64  `json:"total" db:"total"`
	Method    string `json:"method" db:"method,size=10"` // "cash" | "khqr"
	Paid      bool   `json:"paid" db:"paid"`
	CreatedAt int64  `json:"created_at" db:"created_at,index"`
}

// Config [Public]: settings and dependencies.
type Config struct {
	Router   gin.IRouter                                                                     // r, required
	Auth     authapi.Authenticator                                                           // auth, required
	DB       *sql.DB                                                                         // db.DB, required
	Admin    gin.HandlerFunc                                                                 // perms.Require("pos", "sell"), required
	Products func(ctx context.Context) ([]Product, error)                                    // your list of products, required
	Pay      func(ctx context.Context, ref string, cents int64, back string) (string, error) // nil = cash only
	Dialect  string                                                                          // "sqlite" (default) | "postgres" | "mysql"
	Table    string                                                                          // "nz_pos_sales" (default)
	Prefix   string                                                                          // "/pos" (default)
	Shop     string                                                                          // "Shop" (default), on the receipt
	Logger   *slog.Logger                                                                    // slog.Default() (default)
}

// Module [Public]: counter sales.
type Module struct {
	config Config
	table  dbtable.Table[Sale]
}

// New [Public]: creates the module.
func New(config Config) *Module {
	if config.Dialect == "" {
		config.Dialect = "sqlite"
	}
	if config.Table == "" {
		config.Table = "nz_pos_sales"
	}
	if config.Prefix == "" {
		config.Prefix = "/pos"
	}
	if config.Shop == "" {
		config.Shop = "Shop"
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &Module{config, dbtable.Table[Sale]{DB: config.DB, Dialect: config.Dialect, Name: config.Table}}
}

// Init [Public]: creates the table and mounts the pages.
func (m *Module) Init() error {
	c := m.config
	if c.Router == nil || c.Auth == nil || c.DB == nil || c.Admin == nil || c.Products == nil {
		return errors.New("pos-ui: Router, Auth, DB, Admin and Products are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := m.table.Sync(ctx); err != nil {
		return fmt.Errorf("pos-ui: %w", err)
	}
	r := c.Router.Group(c.Prefix, c.Auth.RequireAuth(), c.Admin)
	r.GET("", m.handlePage)
	r.GET("/data", m.handleData)
	r.POST("/sales", m.handleSell)
	r.GET("/sales/:id", m.handleReceipt)
	return nil
}

// MarkPaid [Public]: marks a KHQR sale as paid, other refs are ignored, safe to repeat.
func (m *Module) MarkPaid(ctx context.Context, ref string, cents int64) error {
	id, ok := strings.CutPrefix(ref, "pos:")
	if !ok {
		return nil
	}
	_, err := m.table.Exec(ctx, "UPDATE {t} SET paid = ? WHERE id = ? AND total = ? AND method = ?", true, id, cents, "khqr")
	return err
}

// fail [Private]: logs the error and answers 500.
func (m *Module) fail(c *gin.Context, err error) {
	m.config.Logger.Error("pos-ui", "error", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "something went wrong, try again"})
}

// handlePage [Route]: GET /pos
func (m *Module) handlePage(c *gin.Context) {
	// The page reads its address from the trailing path.
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page))
}

// handleData [Route]: GET /pos/data
func (m *Module) handleData(c *gin.Context) {
	products, err := m.config.Products(c.Request.Context())
	if err != nil {
		m.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"products": products, "khqr": m.config.Pay != nil})
}

// handleSell [Route]: POST /pos/sales
func (m *Module) handleSell(c *gin.Context) {
	user, ok := m.config.Auth.CurrentUser(c)
	if !ok {
		c.Status(http.StatusUnauthorized)
		return
	}
	var in struct {
		Method string           `json:"method"`
		Items  map[string]int64 `json:"items"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if c.ContentType() != "application/json" || c.ShouldBindJSON(&in) != nil ||
		len(in.Items) == 0 || len(in.Items) > 50 ||
		!(in.Method == "cash" || in.Method == "khqr" && m.config.Pay != nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "wrong sale"})
		return
	}
	products, err := m.config.Products(c.Request.Context())
	if err != nil {
		m.fail(c, err)
		return
	}
	// Prices come from the server, never from the page.
	var lines []Line
	var total int64
	for _, p := range products {
		qty, wanted := in.Items[p.ID]
		if !wanted {
			continue
		}
		if qty < 1 || qty > 999 || p.Price < 0 || p.Price > 100_000_000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "wrong quantity or price"})
			return
		}
		lines = append(lines, Line{p.Name, p.Price, qty, p.Price * qty})
		total += p.Price * qty
	}
	if len(lines) != len(in.Items) || total < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a product is gone, reload the page"})
		return
	}
	saved, err := json.Marshal(lines)
	if err != nil || len(saved) > 8000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sale is too long"})
		return
	}
	sale := Sale{ID: rand.Text(), UserID: user.ID, Lines: string(saved), Total: total, Method: in.Method, Paid: in.Method == "cash", CreatedAt: time.Now().UnixMilli()}
	if err := m.table.Insert(c.Request.Context(), sale); err != nil {
		m.fail(c, err)
		return
	}
	next := m.config.Prefix + "/sales/" + sale.ID
	if sale.Method == "khqr" {
		if next, err = m.config.Pay(c.Request.Context(), "pos:"+sale.ID, total, next); err != nil {
			m.fail(c, err)
			return
		}
	}
	c.JSON(http.StatusCreated, gin.H{"id": sale.ID, "url": next})
}

// handleReceipt [Route]: GET /pos/sales/:id
func (m *Module) handleReceipt(c *gin.Context) {
	user, ok := m.config.Auth.CurrentUser(c)
	if !ok {
		c.Status(http.StatusUnauthorized)
		return
	}
	sales, err := m.table.Find(c.Request.Context(), "WHERE id = ? AND user_id = ?", c.Param("id"), user.ID)
	if err != nil {
		m.fail(c, err)
		return
	}
	if len(sales) == 0 {
		c.Status(http.StatusNotFound)
		return
	}
	var lines []Line
	if err := json.Unmarshal([]byte(sales[0].Lines), &lines); err != nil {
		m.fail(c, err)
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	if err := receipt.Execute(c.Writer, gin.H{"Shop": m.config.Shop, "Sale": sales[0], "Lines": lines, "Back": m.config.Prefix,
		"When": time.UnixMilli(sales[0].CreatedAt).Format("2006-01-02 15:04")}); err != nil {
		m.config.Logger.Error("pos-ui", "error", err)
	}
}

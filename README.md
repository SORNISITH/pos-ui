# pos-ui: Counter sales with KHQR and a receipt

**[Example](https://sornisith.github.io/example/pos-ui)**

A sell page for a shop: pick products, take cash or KHQR, print the receipt.

## Configuration

```go
var pos *posui.Module
khqr := khqrapi.New(khqrapi.Config{Router: r, DB: db.DB, Dialect: string(db.Dialect), Account: "sok_shop@aclb", Name: "Sok Shop",
	OnPaid: func(ctx context.Context, p khqrapi.Payment) error { return pos.MarkPaid(ctx, p.Ref, p.Amount) },
})
pos = posui.New(posui.Config{
	Router: r, Auth: auth, DB: db.DB, Dialect: string(db.Dialect), Admin: perms.Require("pos", "sell"),
	Products: func(ctx context.Context) ([]posui.Product, error) {
		return []posui.Product{{ID: "tea", Name: "Tea", Price: 150}}, nil
	},
	Pay: func(ctx context.Context, ref string, cents int64, back string) (string, error) {
		return khqr.Pay(ctx, khqrapi.Order{Ref: ref, Title: "Sale", Amount: cents, Back: back})
	},
})
err := pos.Init()
err = khqr.Init()
```

### Config

| Field | Type | Default |
| --- | --- | --- |
| `Router` | `gin.IRouter` | required |
| `Auth` | `authapi.Authenticator` | required |
| `DB` | `*sql.DB` | required |
| `Admin` | `gin.HandlerFunc` | required |
| `Products` | `func(ctx) ([]Product, error)` | required |
| `Pay` | `func(ctx, ref, cents, back) (url, error)` | none = cash only |
| `Dialect` | `string` | `"sqlite"` |
| `Table` | `string` | `"nz_pos_sales"` |
| `Prefix` | `string` | `"/pos"` |
| `Shop` | `string` | `"Shop"` |
| `Logger` | `*slog.Logger` | `slog.Default()` |

## Custom

```go
posui.Config{Prefix: "/counter", Shop: "Sok Shop"}
```

## API

- `New(config)`, `Init()`, `MarkPaid(ctx, ref, cents)`

## Endpoints

| Method | Path | Returns |
| --- | --- | --- |
| `GET` | `/pos` | sell page |
| `GET` | `/pos/data` | products |
| `POST` | `/pos/sales` | `201` sale id and next page |
| `GET` | `/pos/sales/:id` | receipt of your own sale |

## Limits

- USD cents only.
- No stock, discounts, refunds or daily report.
- Without a Bakong token, confirm KHQR payments on `/khqr/admin`.

## Example

```sh
go run ./example # http://127.0.0.1:8084
```

- A demo login lets everyone in: for your own computer only.

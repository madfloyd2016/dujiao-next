package protection

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/config"
	cardcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cards "github.com/dujiao-next/internal/modules/cardsecret/domain"
	cardstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
	delivery "github.com/dujiao-next/internal/modules/fulfillment/domain"
	payments "github.com/dujiao-next/internal/modules/payment/domain"
	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	procurement "github.com/dujiao-next/internal/modules/procurement/domain"
	procstore "github.com/dujiao-next/internal/modules/procurement/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

const testSecret = "test database encryption root for protected fields"

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func testDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	requireOK(t, err)
	raw, err := db.DB()
	requireOK(t, err)
	t.Cleanup(func() { raw.Close() })
	requireOK(t, db.AutoMigrate(&cards.Secret{}, &payments.PaymentChannel{}, &delivery.Fulfillment{}, &procurement.Order{}))
	return db
}

type deliveryOrder struct {
	ID          uint
	Fulfillment *delivery.Fulfillment `gorm:"foreignKey:OrderID"`
}

func TestProtectedFieldsRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	db := testDB(t, path)
	requireOK(t, Preflight(db, testSecret, false))
	requireOK(t, Enable(db, testSecret, false))
	items := []cards.Secret{{Secret: "example-code", ProductID: 1}, {Secret: "example-code", ProductID: 1}}
	store := cardstore.New(db)
	requireOK(t, store.CreateBatch(items))
	if items[0].Secret != "example-code" || items[0].ID == 0 {
		t.Fatal("batch write changed original")
	}
	var raw []string
	requireOK(t, db.Table("card_secrets").Order("id").Pluck("secret", &raw).Error)
	if len(raw) != 2 || raw[0] == raw[1] || !strings.HasPrefix(raw[0], prefix) {
		t.Fatalf("storage must use unique ciphertext")
	}
	list, total, err := store.List(cardcontract.ListFilter{Secret: "EXAMPLE-CODE"})
	requireOK(t, err)
	if total != 2 || list[0].Secret != "example-code" {
		t.Fatalf("lookup: %v", list)
	}
	requireOK(t, store.Update(&cards.Secret{ID: items[0].ID, ProductID: 1, Secret: "changed-code"}))
	got, err := store.GetByID(items[0].ID)
	requireOK(t, err)
	if got.Secret != "changed-code" {
		t.Fatal("update failed")
	}
	if err := db.Model(got).Update("secret", "unprotected").Error; err == nil {
		t.Fatal("unprotected update allowed")
	}
	channel := payments.PaymentChannel{ProviderType: "example", ConfigJSON: jsonmap.JSON{"private_key": "example-payment-key"}}
	requireOK(t, db.Create(&channel).Error)
	channel.ConfigJSON["mode"] = "test"
	requireOK(t, db.Save(&channel).Error)
	if channel.ConfigJSON["private_key"] != "example-payment-key" {
		t.Fatal("write changed channel")
	}
	requireOK(t, db.AutoMigrate(&deliveryOrder{}))
	requireOK(t, db.Create(&deliveryOrder{ID: 9}).Error)
	requireOK(t, db.Create(&delivery.Fulfillment{OrderID: 9, Payload: "delivery-code"}).Error)
	for query, plain := range map[string]string{"SELECT config_json FROM payment_channels": "example-payment-key", "SELECT payload FROM fulfillments": "delivery-code"} {
		var stored string
		requireOK(t, db.Raw(query).Row().Scan(&stored))
		if strings.Contains(stored, plain) || !strings.Contains(stored, prefix) {
			t.Fatal("unencrypted sensitive data")
		}
	}
	reopened := testDB(t, path)
	if err := Preflight(reopened, testSecret+"different", false); err == nil {
		t.Fatal("wrong key accepted")
	}
	requireOK(t, Preflight(reopened, testSecret, false))
	requireOK(t, Enable(reopened, testSecret, false))
	var loaded payments.PaymentChannel
	requireOK(t, reopened.First(&loaded, channel.ID).Error)
	if loaded.ConfigJSON["private_key"] != "example-payment-key" || loaded.ConfigJSON["mode"] != "test" {
		t.Fatal("lost payment config")
	}
	var order deliveryOrder
	requireOK(t, reopened.Preload("Fulfillment").First(&order, 9).Error)
	if order.Fulfillment == nil || order.Fulfillment.Payload != "delivery-code" {
		t.Fatal("preloaded delivery did not decrypt")
	}
	requireOK(t, reopened.Exec("UPDATE card_secrets SET secret = ? WHERE id = ?", raw[0]+"!", items[0].ID).Error)
	if _, err := cardstore.New(reopened).GetByID(items[0].ID); err == nil {
		t.Fatal("invalid ciphertext accepted")
	}
}

func TestProcurementDeliveryRoundTrip(t *testing.T) {
	db := testDB(t, filepath.Join(t.TempDir(), "orders.db"))
	requireOK(t, Enable(db, testSecret, false))
	requireOK(t, db.Exec("ALTER TABLE orders ADD COLUMN status TEXT").Error)
	requireOK(t, db.Exec("ALTER TABLE orders ADD COLUMN deleted_at DATETIME").Error)
	requireOK(t, db.Exec("ALTER TABLE orders ADD COLUMN updated_at DATETIME").Error)
	requireOK(t, db.Exec("INSERT INTO orders (id,status) VALUES (1,'paid')").Error)
	store := procstore.New(db)
	row := procurement.Order{LocalOrderID: 1, Status: "pending"}
	requireOK(t, store.Create(&row))
	lifecycle := store.NewLifecycle(nil, nil, config.EmailConfig{})
	const data = "procurement-example"
	for range 2 {
		ok, err := lifecycle.DeliverUpstreamOrder(1, &procurementcontract.Fulfillment{Payload: data}, time.Now())
		requireOK(t, err)
		if !ok {
			t.Fatal("delivery failed")
		}
	}
	update := map[string]any{"upstream_payload": data}
	ok, err := store.UpdateStatus(row.ID, "pending", "fulfilled", update)
	requireOK(t, err)
	if !ok || update["upstream_payload"] != data {
		t.Fatal("status update failed or changed input")
	}
	for _, query := range []string{"SELECT payload FROM fulfillments", "SELECT upstream_payload FROM procurement_orders"} {
		var stored string
		requireOK(t, db.Raw(query).Row().Scan(&stored))
		if !strings.HasPrefix(stored, prefix) {
			t.Fatal("unencrypted procurement payload")
		}
	}
	var f delivery.Fulfillment
	requireOK(t, db.First(&f).Error)
	requireOK(t, db.First(&row, row.ID).Error)
	if f.Payload != data || row.UpstreamPayload != data {
		t.Fatal("incompatible procurement delivery")
	}
}

func TestLegacyMigrationIsExplicitAtomicAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db := testDB(t, path)
	var batch []cards.Secret
	for i := range 105 {
		batch = append(batch, cards.Secret{ProductID: 2, Secret: fmt.Sprintf("code-%d", i)})
	}
	requireOK(t, db.CreateInBatches(&batch, 50).Error)
	requireOK(t, db.Create(&payments.PaymentChannel{ProviderType: "example", ConfigJSON: jsonmap.JSON{"test": "old-key"}}).Error)
	requireOK(t, db.Exec("UPDATE payment_channels SET config_json = ?", "{\"test\":\"old-key\"}").Error)
	requireOK(t, db.Create(&procurement.Order{ID: 5, UpstreamPayload: "legacy-copy"}).Error)
	requireOK(t, db.Create(&delivery.Fulfillment{OrderID: 4, Payload: prefix + "ambiguous"}).Error)
	if !errors.Is(Preflight(db, testSecret, false), errLegacy) {
		t.Fatal("missing upgrade approval")
	}
	if Enable(db, testSecret, true) == nil {
		t.Fatal("ambiguous value should have aborted conversion")
	}
	var first cards.Secret
	requireOK(t, db.First(&first).Error)
	if first.Secret != "code-0" {
		t.Fatal("partial conversion")
	}
	requireOK(t, db.Model(&delivery.Fulfillment{}).Where("order_id = 4").Update("payload", "oldcode").Error)
	requireOK(t, Preflight(db, testSecret, true))
	requireOK(t, Enable(db, testSecret, true))
	reopened := testDB(t, path)
	requireOK(t, Enable(reopened, testSecret, true))
	var output []cards.Secret
	requireOK(t, reopened.Order("id").Find(&output).Error)
	if len(output) != 105 || output[104].Secret != "code-104" {
		t.Fatal("incorrect batch conversion")
	}
	var channel payments.PaymentChannel
	requireOK(t, reopened.First(&channel).Error)
	if channel.ConfigJSON["test"] != "old-key" {
		t.Fatal("lost config")
	}
	var legacy procurement.Order
	requireOK(t, reopened.First(&legacy, 5).Error)
	if legacy.UpstreamPayload != "legacy-copy" {
		t.Fatal("lost procurement payload")
	}
	var f delivery.Fulfillment
	requireOK(t, reopened.First(&f).Error)
	if f.Payload != "oldcode" {
		t.Fatal("lost delivery")
	}
}

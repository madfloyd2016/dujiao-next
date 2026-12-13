package protection

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	cardcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cards "github.com/dujiao-next/internal/modules/cardsecret/domain"
	cardstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
	delivery "github.com/dujiao-next/internal/modules/fulfillment/domain"
	payments "github.com/dujiao-next/internal/modules/payment/domain"
	procurement "github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresFieldProtection(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	requireOK(t, err)
	sqlDB, err := db.DB()
	requireOK(t, err)
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	schema := fmt.Sprintf("dj_protection_%d", time.Now().UnixNano())
	requireOK(t, db.Exec("CREATE SCHEMA "+schema).Error)
	defer func() { requireOK(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error) }()
	requireOK(t, db.Exec("SET search_path TO "+schema).Error)
	requireOK(t, db.AutoMigrate(&cards.Secret{}, &payments.PaymentChannel{}, &delivery.Fulfillment{}, &procurement.Order{}))
	requireOK(t, db.Create(&cards.Secret{Secret: "example-code", ProductID: 7}).Error)
	requireOK(t, db.Create(&payments.PaymentChannel{ProviderType: "test", ConfigJSON: jsonmap.JSON{"key": "previous"}}).Error)
	if !errors.Is(Preflight(db, testSecret, false), errLegacy) {
		t.Fatal("expected explicit migration")
	}
	requireOK(t, Enable(db, testSecret, true))
	if Preflight(db, testSecret+"invalid", false) == nil {
		t.Fatal("wrong key accepted")
	}
	requireOK(t, Preflight(db, testSecret, false))
	list, total, err := cardstore.New(db).List(cardcontract.ListFilter{Secret: "example-code"})
	requireOK(t, err)
	if total != 1 || len(list) != 1 || list[0].Secret != "example-code" {
		t.Fatal("migrated card lookup failed")
	}
	var channel payments.PaymentChannel
	requireOK(t, db.First(&channel).Error)
	if channel.ConfigJSON["key"] != "previous" {
		t.Fatal("migration lost payment configuration")
	}
	channel.ConfigJSON["key"] = "updated"
	requireOK(t, db.Save(&channel).Error)
	var stored string
	requireOK(t, db.Raw("SELECT config_json::text FROM payment_channels").Row().Scan(&stored))
	if !strings.Contains(stored, prefix) || strings.Contains(stored, "updated") {
		t.Fatal("payment config stored in plaintext")
	}
	var reloaded payments.PaymentChannel
	requireOK(t, db.First(&reloaded).Error)
	if reloaded.ConfigJSON["key"] != "updated" {
		t.Fatal("payment config update failed")
	}
}

package protection

import (
	"errors"
	"strings"

	cards "github.com/dujiao-next/internal/modules/cardsecret/domain"
	delivery "github.com/dujiao-next/internal/modules/fulfillment/domain"
	payments "github.com/dujiao-next/internal/modules/payment/domain"
	procurement "github.com/dujiao-next/internal/modules/procurement/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type keyCheck struct {
	ID    uint   `gorm:"primaryKey;autoIncrement:false"`
	Token string `gorm:"not null"`
}

func (keyCheck) TableName() string { return "dj_field_protection" }

func (v *vault) installed(db *gorm.DB) (bool, error) {
	if !db.Migrator().HasTable(&keyCheck{}) {
		return false, nil
	}
	var record keyCheck
	err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", 1).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	check, err := v.open("check", record.Token)
	if err != nil || check != "dujiao-next/v1" {
		return false, errors.New("app.secret_key does not match this database; restore the original secret")
	}
	return true, nil
}

var errLegacy = errors.New("existing data requires an offline backup and a one-time startup with DJ_MIGRATE_PLAINTEXT=1")

// Preflight must run before the ordinary schema/data migrations.
func Preflight(db *gorm.DB, secret string, upgrade bool) error {
	v, err := newVault(secret)
	if err != nil {
		return err
	}
	ready, err := v.installed(db)
	if err != nil || ready || upgrade {
		return err
	}
	for _, model := range []any{&cards.Secret{}, &delivery.Fulfillment{}, &payments.PaymentChannel{}, &procurement.Order{}} {
		if !db.Migrator().HasTable(model) {
			continue
		}
		var ids []uint
		if err := db.Unscoped().Model(model).Limit(1).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			return errLegacy
		}
	}
	return nil
}

// Enable is called once per process after AutoMigrate. The marker and all
// encrypted rows commit together, including soft-deleted rows. Never run
// old writers concurrently with the one-time migration.
func Enable(db *gorm.DB, secret string, upgrade bool) error {
	v, err := newVault(secret)
	if err != nil {
		return err
	}
	if err := db.AutoMigrate(&keyCheck{}); err != nil {
		return err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		ready, err := v.installed(tx)
		if err != nil || ready {
			return err
		}
		if err := convert[cards.Secret](tx, v, upgrade); err != nil {
			return err
		}
		if err := convert[delivery.Fulfillment](tx, v, upgrade); err != nil {
			return err
		}
		if err := convert[payments.PaymentChannel](tx, v, upgrade); err != nil {
			return err
		}
		if err := convert[procurement.Order](tx, v, upgrade); err != nil {
			return err
		}
		return tx.Create(&keyCheck{ID: 1, Token: v.seal("check", "dujiao-next/v1")}).Error
	})
	if err != nil {
		return err
	}
	return db.Use(v)
}

func convert[T any](tx *gorm.DB, v *vault, upgrade bool) error {
	var rows []T
	return tx.Unscoped().FindInBatches(&rows, 100, func(batch *gorm.DB, _ int) error {
		if !upgrade {
			return errLegacy
		}
		for i := range rows {
			row := &rows[i]
			if looksProtected(row) {
				return errors.New("unexpected encrypted data without a key marker; restore a consistent backup")
			}
			if _, err := v.protect(row); err != nil {
				return err
			}
			updates := map[string]any{}
			switch item := any(row).(type) {
			case *cards.Secret:
				updates["secret"] = item.Secret
				updates["secret_index"] = item.SecretIndex
			case *delivery.Fulfillment:
				updates["payload"] = item.Payload
			case *procurement.Order:
				updates["upstream_payload"] = item.UpstreamPayload
			case *payments.PaymentChannel:
				updates["config_json"] = item.ConfigJSON
			}
			if err := batch.Unscoped().Model(row).UpdateColumns(updates).Error; err != nil {
				return err
			}
		}
		return nil
	}).Error
}

func looksProtected(row any) bool {
	switch item := row.(type) {
	case *cards.Secret:
		return strings.HasPrefix(item.Secret, prefix)
	case *delivery.Fulfillment:
		return strings.HasPrefix(item.Payload, prefix)
	case *procurement.Order:
		return strings.HasPrefix(item.UpstreamPayload, prefix)
	case *payments.PaymentChannel:
		_, ok := item.ConfigJSON[envelope]
		return ok
	}
	return false
}

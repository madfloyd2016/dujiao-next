// Package protection installs authenticated field encryption on the application
// database after schema migration and before any HTTP or worker activity.
package protection

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"

	cards "github.com/dujiao-next/internal/modules/cardsecret/domain"
	payments "github.com/dujiao-next/internal/modules/payment/domain"
	procurement "github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"gorm.io/gorm"
)

const prefix = "dj:sealed:v1:"
const envelope = "_dj_sealed_v1"

type vault struct {
	cipher    cipher.AEAD
	lookupKey []byte
}

func newVault(secret string) (*vault, error) {
	if len(strings.TrimSpace(secret)) < 32 {
		return nil, errors.New("field encryption requires a strong application secret")
	}
	derive := func(label string) []byte {
		m := hmac.New(sha256.New, []byte(secret))
		m.Write([]byte("dujiao-next/v1/" + label))
		return m.Sum(nil)
	}
	block, err := aes.NewCipher(derive("field-encryption"))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &vault{cipher: aead, lookupKey: derive("card-lookup")}, nil
}

func (v *vault) seal(scope, value string) string {
	return prefix + base64.RawStdEncoding.EncodeToString(v.cipher.Seal(nil, nil, []byte(value), []byte(scope)))
}

func (v *vault) open(scope, value string) (string, error) {
	if !strings.HasPrefix(value, prefix) {
		return "", errors.New("unencrypted protected field")
	}
	sealed, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(value, prefix))
	if err != nil {
		return "", errors.New("invalid encrypted field")
	}
	plain, err := v.cipher.Open(nil, nil, sealed, []byte(scope))
	if err != nil {
		return "", errors.New("protected field authentication failed")
	}
	return string(plain), nil
}

// CardLookup allows exact matches without retaining a plaintext search column.
func (v *vault) CardLookup(value string) string {
	m := hmac.New(sha256.New, v.lookupKey)
	m.Write([]byte(strings.ToLower(strings.TrimSpace(value))))
	return hex.EncodeToString(m.Sum(nil))
}

// Both the fulfillment store and the procurement lifecycle persist deliveries.
type fulfillmentRow interface {
	FulfillmentPayload() (uint, *string)
}

func (v *vault) protect(row any) (func(), error) {
	switch item := row.(type) {
	case *cards.Secret:
		plain := item.Secret
		item.SecretIndex = v.CardLookup(plain)
		item.Secret = v.seal(fmt.Sprintf("card/%d/%d", item.ProductID, item.SKUID), plain)
		return func() { item.Secret = plain }, nil
	case fulfillmentRow:
		orderID, payload := item.FulfillmentPayload()
		plain := *payload
		*payload = v.seal(fmt.Sprintf("delivery/%d", orderID), plain)
		return func() { *payload = plain }, nil
	case *procurement.Order:
		if item.UpstreamPayload == "" {
			return nil, nil
		}
		if item.ID == 0 {
			return nil, errors.New("upstream payload requires a saved procurement order")
		}
		plain := item.UpstreamPayload
		item.UpstreamPayload = v.seal(fmt.Sprintf("procurement/%d", item.ID), plain)
		return func() { item.UpstreamPayload = plain }, nil
	case *payments.PaymentChannel:
		plain := item.ConfigJSON
		data, err := json.Marshal(plain)
		if err != nil {
			return nil, err
		}
		item.ConfigJSON = jsonmap.JSON{envelope: v.seal("channel/"+item.ProviderType, string(data))}
		return func() { item.ConfigJSON = plain }, nil
	}
	return nil, nil
}

func (v *vault) unprotect(row any) error {
	var err error
	switch item := row.(type) {
	case *cards.Secret:
		if item.Secret == "" {
			return nil
		} // projection without the protected column
		item.Secret, err = v.open(fmt.Sprintf("card/%d/%d", item.ProductID, item.SKUID), item.Secret)
	case fulfillmentRow:
		orderID, payload := item.FulfillmentPayload()
		if *payload != "" {
			*payload, err = v.open(fmt.Sprintf("delivery/%d", orderID), *payload)
		}
	case *procurement.Order:
		if item.UpstreamPayload != "" {
			item.UpstreamPayload, err = v.open(fmt.Sprintf("procurement/%d", item.ID), item.UpstreamPayload)
		}
	case *payments.PaymentChannel:
		if item.ConfigJSON == nil {
			return nil
		}
		token, _ := item.ConfigJSON[envelope].(string)
		item.ConfigJSON = nil
		var raw string
		raw, err = v.open("channel/"+item.ProviderType, token)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &item.ConfigJSON)
		}
	}
	return err
}

func (*vault) Name() string { return "dujiao:field-protection" }

func (v *vault) Initialize(db *gorm.DB) error {
	if err := db.Callback().Create().Before("gorm:create").Register("dujiao:seal", v.beforeWrite); err != nil {
		return err
	}
	if err := db.Callback().Create().After("gorm:create").Before("gorm:save_after_associations").Register("dujiao:restore", restore); err != nil {
		return err
	}
	if err := db.Callback().Update().Before("gorm:update").Register("dujiao:seal", v.beforeWrite); err != nil {
		return err
	}
	if err := db.Callback().Update().After("gorm:update").Before("gorm:save_after_associations").Register("dujiao:restore", restore); err != nil {
		return err
	}
	return db.Callback().Query().After("gorm:query").Before("gorm:preload").Register("dujiao:open", func(tx *gorm.DB) {
		if tx.RowsAffected > 0 && tx.Error == nil {
			visit(tx, v.unprotect)
		}
	})
}

// GORM passes a struct, a slice (including CreateInBatches), or a slice of
// pointers for preloads. Ignore unrelated tables and aggregate projections.
func visit(tx *gorm.DB, fn func(any) error) {
	stmt := tx.Statement
	if stmt.Schema == nil {
		return
	}
	switch stmt.Schema.Table {
	case "card_secrets", "fulfillments", "payment_channels", "procurement_orders":
	default:
		return
	}
	rows := stmt.ReflectValue
	if !rows.IsValid() {
		return
	}
	if rows.Kind() == reflect.Struct && rows.CanAddr() {
		if err := fn(rows.Addr().Interface()); err != nil {
			tx.AddError(err)
		}
		return
	}
	if rows.Kind() != reflect.Slice && rows.Kind() != reflect.Array {
		return
	}
	for i := 0; i < rows.Len(); i++ {
		row := reflect.Indirect(rows.Index(i))
		if !row.IsValid() || row.Kind() != reflect.Struct || !row.CanAddr() {
			continue
		}
		if err := fn(row.Addr().Interface()); err != nil {
			tx.AddError(err)
			return
		}
	}
}

const restoreKey = "dujiao:restore-fields"

func (v *vault) beforeWrite(tx *gorm.DB) {
	if tx.Error != nil {
		return
	}
	// Only procurement status updates supply the binding ID for a protected
	// field. Preserve the caller's map and reject other partial writes.
	if values, ok := tx.Statement.Dest.(map[string]any); ok {
		if s := tx.Statement.Schema; s != nil {
			for name := range values {
				field := s.LookUpField(name)
				if field == nil {
					continue
				}
				switch s.Table + "." + field.DBName {
				case "procurement_orders.upstream_payload":
					order, ok := tx.Statement.Model.(*procurement.Order)
					plain, text := values[name].(string)
					if !ok || order.ID == 0 || !text || name != "upstream_payload" {
						tx.AddError(errors.New("upstream payload requires a procurement order ID and text"))
						return
					}
					sealed := maps.Clone(values)
					sealed[name] = v.seal(fmt.Sprintf("procurement/%d", order.ID), plain)
					tx.Statement.Dest = sealed
				case "card_secrets.secret", "card_secrets.secret_index", "payment_channels.config_json", "fulfillments.payload":
					tx.AddError(errors.New("protected fields require a full model write"))
					return
				}
			}
		}
		return
	}
	var restoreFields []func()
	visit(tx, func(row any) error {
		undo, err := v.protect(row)
		if undo != nil {
			restoreFields = append(restoreFields, undo)
		}
		return err
	})
	if len(restoreFields) > 0 {
		tx.Statement.Settings.Store(restoreKey, restoreFields)
	}
}

// Restore the caller's object even if the database rejected the write.
func restore(tx *gorm.DB) {
	if saved, ok := tx.Statement.Settings.LoadAndDelete(restoreKey); ok {
		for _, undo := range saved.([]func()) {
			undo()
		}
	}
}

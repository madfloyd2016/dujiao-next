package application_test

import (
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	ordergormstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletgormstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// 事务外读取的是扣款前的快照，锁定行包含已提交的余额分配。
type orderBeforeAllocation struct {
	ordercontract.Store
	before orderdomain.Order
}

func (s orderBeforeAllocation) GetByID(id uint) (*orderdomain.Order, error) {
	return &s.before, nil
}

func (s orderBeforeAllocation) GetByIDAndUser(id, userID uint) (*orderdomain.Order, error) {
	return &s.before, nil
}

func TestCancelUsesLockedWalletAllocation(t *testing.T) {
	for _, actor := range []string{"user", "admin", "timeout"} {
		t.Run(actor, func(t *testing.T) {
			db := setupCancelPaymentTestDB(t, "locked_wallet")
			if err := db.AutoMigrate(&walletdomain.Account{}, &walletdomain.Transaction{}); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			expiresAt := now.Add(-time.Minute)
			order := newPendingOrderForCancel("CANCEL-MIXED", 12, nil, now)
			order.ExpiresAt = &expiresAt
			if err := db.Create(order).Error; err != nil {
				t.Fatal(err)
			}
			store := orderBeforeAllocation{Store: ordergormstore.New(db, "test-guest-credential-secret-with-32-bytes"), before: *order}
			credit := decimal.NewFromInt(35)
			if err := db.Create(&walletdomain.Account{UserID: order.UserID, Balance: money.FromDecimal(credit)}).Error; err != nil {
				t.Fatal(err)
			}
			repo := walletgormstore.New(db)
			wallet := walletapp.NewService(walletapp.Options{Repository: repo, Transactions: repo})
			if err := store.WithinTransaction(func(tx ordercontract.Transaction) error {
				_, err := orderapp.ApplyWalletBalance(wallet, tx, order, true)
				return err
			}); err != nil || !order.WalletPaidAmount.Decimal.Equal(credit) {
				t.Fatalf("allocate wallet: paid=%s, err=%v", order.WalletPaidAmount, err)
			}

			svc := orderapp.NewOrderService(orderapp.OrderServiceOptions{OrderStore: store, WalletService: wallet})
			var updated *orderdomain.Order
			var err error
			switch actor {
			case "user":
				updated, err = svc.CancelOrder(order.ID, order.UserID)
			case "admin":
				updated, err = svc.UpdateOrderStatus(order.ID, constants.OrderStatusCanceled)
			case "timeout":
				updated, err = svc.CancelExpiredOrder(order.ID)
			}
			if err != nil || updated == nil || updated.Status != constants.OrderStatusCanceled || !updated.WalletPaidAmount.Decimal.IsZero() {
				t.Fatalf("cancel: order=%+v, err=%v", updated, err)
			}
			stored, err := store.Store.GetByID(order.ID)
			if err != nil || stored == nil || stored.Status != constants.OrderStatusCanceled || !stored.WalletPaidAmount.Decimal.IsZero() {
				t.Fatalf("persisted order=%+v, err=%v", stored, err)
			}
			var account walletdomain.Account
			if err := db.First(&account, "user_id = ?", order.UserID).Error; err != nil || !account.Balance.Decimal.Equal(credit) {
				t.Fatalf("expected full refund, account=%+v err=%v", account, err)
			}
		})
	}
}

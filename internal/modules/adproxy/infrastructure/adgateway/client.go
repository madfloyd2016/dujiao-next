package adgateway

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/dujiao-next/internal/modules/adproxy/contract"
	"github.com/dujiao-next/internal/modules/adproxy/domain"
)

// Client 为旧版后台提供空广告位，不建立网络连接。
type Client struct{}

var _ contract.Gateway = (*Client)(nil)

func New() *Client { return &Client{} }

// NewClient 保留旧构造签名，即使显式传入地址也禁用外联。
func NewClient(_ *http.Client, _ string) *Client { return New() }

func (*Client) RenderSlot(context.Context, string, map[string]string) (*domain.RenderResponse, error) {
	return nil, nil
}

func (*Client) ReportImpression(context.Context, json.RawMessage) error {
	return nil
}

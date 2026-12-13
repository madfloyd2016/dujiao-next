package adproxyhttp

import (
	"context"
	"encoding/json"
	"net/http"

	adproxydomain "github.com/dujiao-next/internal/modules/adproxy/domain"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

// AdminService 是后台广告代理端口。
type AdminService interface {
	RenderSlot(ctx context.Context, slotCode string, params map[string]string) (*adproxydomain.RenderResponse, error)
	ReportImpression(ctx context.Context, payload json.RawMessage) error
}

// AdminHandler 处理后台广告代理请求。
type AdminHandler struct {
	ads AdminService
}

func NewAdminHandler(ads AdminService) *AdminHandler {
	if ads == nil {
		panic("adproxy admin handler: ads is nil")
	}
	return &AdminHandler{ads: ads}
}

// GetAdRender 为旧版后台保留广告位接口，默认返回空结果。
func (h *AdminHandler) GetAdRender(c *gin.Context) {
	slotCode := c.Param("slotCode")
	if slotCode == "" {
		response.Error(c, http.StatusBadRequest, "slot_code is required")
		return
	}

	params := make(map[string]string)
	for _, key := range []string{"tenant", "client", "locale"} {
		if v := c.Query(key); v != "" {
			params[key] = v
		}
	}

	data, err := h.ads.RenderSlot(c.Request.Context(), slotCode, params)
	if err != nil {
		response.Success(c, nil)
		return
	}

	response.Success(c, data)
}

// PostAdImpression 兼容旧版后台，不读取或转发曝光数据。
func (h *AdminHandler) PostAdImpression(c *gin.Context) {
	response.Success(c, nil)
}

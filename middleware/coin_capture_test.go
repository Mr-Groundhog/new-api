package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withSidebarModulesAdmin(t *testing.T, raw string) {
	t.Helper()

	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previous, hadPrevious := common.OptionMap["SidebarModulesAdmin"]
	common.OptionMap["SidebarModulesAdmin"] = raw
	common.OptionMapRWMutex.Unlock()

	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		if hadPrevious {
			common.OptionMap["SidebarModulesAdmin"] = previous
			return
		}
		delete(common.OptionMap, "SidebarModulesAdmin")
	})
}

func TestGameStartEnabledUsesGameCenterModule(t *testing.T) {
	tests := []struct {
		name       string
		sidebar    string
		middleware func() gin.HandlerFunc
		wantStatus int
		wantCode   string
	}{
		{
			name:       "game center start is blocked when game center is disabled",
			sidebar:    `{"personal":{"enabled":true,"gameCenter":false,"welfareAirdrop":true}}`,
			middleware: GameCenterStartEnabled,
			wantStatus: http.StatusForbidden,
			wantCode:   "GAME_CENTER_DISABLED",
		},
		{
			name:       "coin capture start is blocked when game center is disabled",
			sidebar:    `{"personal":{"enabled":true,"gameCenter":false,"welfareAirdrop":true}}`,
			middleware: CoinCaptureStartEnabled,
			wantStatus: http.StatusForbidden,
			wantCode:   "COIN_CAPTURE_DISABLED",
		},
		{
			name:       "disabling welfare airdrop does not block game center start",
			sidebar:    `{"personal":{"enabled":true,"gameCenter":true,"welfareAirdrop":false}}`,
			middleware: GameCenterStartEnabled,
			wantStatus: http.StatusOK,
		},
		{
			name:       "disabling welfare airdrop does not block coin capture start",
			sidebar:    `{"personal":{"enabled":true,"gameCenter":true,"welfareAirdrop":false}}`,
			middleware: CoinCaptureStartEnabled,
			wantStatus: http.StatusOK,
		},
		{
			name:       "legacy configuration without game center defaults to enabled",
			sidebar:    `{"personal":{"enabled":true,"welfareAirdrop":false}}`,
			middleware: GameCenterStartEnabled,
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			withSidebarModulesAdmin(t, tc.sidebar)

			gin.SetMode(gin.TestMode)
			handled := false
			router := gin.New()
			router.POST("/start", tc.middleware(), func(c *gin.Context) {
				handled = true
				c.JSON(http.StatusOK, gin.H{"success": true})
			})

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/start", nil)
			router.ServeHTTP(recorder, request)

			require.Equal(t, tc.wantStatus, recorder.Code)
			assert.Equal(t, tc.wantStatus == http.StatusOK, handled)
			if tc.wantCode != "" {
				assert.Contains(t, recorder.Body.String(), tc.wantCode)
			}
		})
	}
}

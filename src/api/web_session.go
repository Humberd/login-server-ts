package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/opentibiabr/login-server/src/configs"
	grpc_login_server "github.com/opentibiabr/login-server/src/grpc"
	"github.com/opentibiabr/login-server/src/logger"
	"github.com/opentibiabr/login-server/src/serviceerrors"
)

const webSessionContextKey = "login-server.web-session"

// The names ots-web gives its cookie (apps/api/src/auth/session-cookie.ts).
const (
	webSessionCookie       = "ots_session"
	webSessionCookieSecure = "__Host-ots_session"
)

func (_api *Api) initializeWebSessions() {
	origin, err := configs.GetLoginWebSessionOrigin()
	if err != nil {
		logger.Error(err)
	}
	if origin != "" && !_api.authTypeAllowsWebSessions() {
		logger.Warn(configs.EnvLoginWebSessionOriginKey + " has no effect: authType in config.lua is not session")
		origin = ""
	}
	_api.WebSessionOrigin = origin
}

// Without SERVER_PATH the login server knows no authType and hands out session keys, so it takes sessions too.
func (_api *Api) authTypeAllowsWebSessions() bool {
	return _api.ServerPath == "" || _api.LuaConfigManager.GetString("authType") == "session"
}

// Ahead of gin's recovery, which prints the headers of a request whose connection broke.
func (_api *Api) takeCookies(c *gin.Context) {
	if token := _api.webSessionToken(c.Request); token != "" {
		c.Set(webSessionContextKey, token)
	}
	c.Request.Header.Del("Cookie")
}

// The cookie goes along with every request to this host, also from other pages; the Origin says which page asks.
func (_api *Api) webSessionToken(request *http.Request) string {
	if _api.WebSessionOrigin == "" || request.Header.Get("Origin") != _api.WebSessionOrigin {
		return ""
	}
	name := webSessionCookie
	if strings.HasPrefix(_api.WebSessionOrigin, "https:") {
		name = webSessionCookieSecure
	}
	cookie, err := request.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (_api *Api) loginWithWebSession(c *gin.Context) {
	token := c.GetString(webSessionContextKey)
	if token == "" {
		writePublicError(c, serviceerrors.NoWebSession())
		return
	}
	res := grpc_login_server.LoginWithWebSession(c.Request.Context(), _api.DB, token, c.ClientIP())
	if res.GetError() != nil {
		c.JSON(http.StatusOK, buildErrorPayloadFromMessage(res))
		return
	}
	c.JSON(http.StatusOK, buildPayloadFromMessage(res, bindLoginRequest(c).payload))
}

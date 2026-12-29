package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/opentibiabr/login-server/src/api/limiter"
	"github.com/opentibiabr/login-server/src/api/models"
	"github.com/opentibiabr/login-server/src/database"
	grpc_login_server "github.com/opentibiabr/login-server/src/grpc"
	"github.com/opentibiabr/login-server/src/grpc/login_proto_messages"
	"github.com/opentibiabr/login-server/src/logger"
	"github.com/opentibiabr/login-server/src/serviceerrors"
	"google.golang.org/grpc/metadata"
)

const temporaryErrorCode = 2
const temporaryErrorMessage = "Internal error. Please try again later or contact customer support if the problem persists."

const loginRequestContextKey = "login-server.request"

type boundLoginRequest struct {
	payload models.RequestPayload
	err     error
}

// The rate limiter reads the body first to pick the bucket, so the handler reuses that read.
func bindLoginRequest(c *gin.Context) *boundLoginRequest {
	if request, exists := c.Get(loginRequestContextKey); exists {
		return request.(*boundLoginRequest)
	}

	request := &boundLoginRequest{}
	if c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxLoginBodyBytes)
	}
	request.err = c.ShouldBindJSON(&request.payload)
	c.Set(loginRequestContextKey, request)
	return request
}

// The client's bootstrap requests get a bucket of their own so they never eat into the login quota.
func loginRateLimitKey(ipLimiter *limiter.IPRateLimiter) func(*gin.Context, string) (string, bool) {
	return func(c *gin.Context, ip string) (string, bool) {
		if c.Request.Method != http.MethodPost {
			return ip, true
		}
		switch c.FullPath() {
		case "/", "/login", "/login.php":
		default:
			return ip, true
		}

		publicKey := "public:" + ip
		if !ipLimiter.CanAllowAny(ip, publicKey) {
			return ip, false
		}
		request := bindLoginRequest(c)
		if request.err == nil {
			switch request.payload.Type {
			case "cacheinfo", "news", "newsviewed", "eventschedule", "boostedcreature":
				return publicKey, true
			}
		}
		return ip, true
	}
}

func (_api *Api) login(c *gin.Context) {
	request := bindLoginRequest(c)
	if request.err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	payload := request.payload

	switch payload.Type {
	case "cacheinfo", "news", "newsviewed":
		c.JSON(http.StatusOK, buildTemporaryErrorPayload())
	case "eventschedule":
		database.HandleEventSchedule(c, _api.eventSchedulePath())
	case "boostedcreature":
		database.HandleBoostedCreature(c, _api.DB, &_api.BoostedCreatureID)
	case "login":
		if payload.Email == "" && payload.Password == "" {
			_api.loginWithWebSession(c)
			return
		}
		if _api.GrpcConnection == nil {
			writePublicError(c, serviceerrors.LoginService(
				serviceerrors.CodeLoginServiceUnavailable,
				"LOGIN_SERVICE_UNAVAILABLE",
				fmt.Errorf("grpc connection is nil"),
			))
			return
		}

		grpcClient := login_proto_messages.NewLoginServiceClient(_api.GrpcConnection)

		res, err := grpcClient.Login(
			metadata.AppendToOutgoingContext(context.Background(), grpc_login_server.ClientIPMetadataKey, c.ClientIP()),
			&login_proto_messages.LoginRequest{Email: payload.Email, Password: payload.Password},
		)

		if err != nil {
			writePublicError(c, serviceerrors.LoginService(
				serviceerrors.CodeLoginServiceUnavailable,
				"LOGIN_SERVICE_UNAVAILABLE",
				err,
			))
			return
		}

		if res.GetError() != nil {
			c.JSON(http.StatusOK, buildErrorPayloadFromMessage(res))
			return
		}

		response := buildPayloadFromMessage(res, payload)
		response.Session.SessionKey = buildSessionKey(response.Session.SessionKey, _api.authTypeIsPassword(), payload.Email, payload.Password)
		c.JSON(http.StatusOK, response)
	default:
		writePublicError(c, serviceerrors.LoginService(
			serviceerrors.CodeUnsupportedRequestType,
			"UNSUPPORTED_REQUEST_TYPE",
			fmt.Errorf("unsupported login request type %q", payload.Type),
		))
	}
}

func (api *Api) authTypeIsPassword() bool {
	if api == nil || api.LuaConfigManager == nil {
		return false
	}
	return api.LuaConfigManager.GetString("authType") == "password"
}

func buildSessionKey(defaultSessionKey string, authTypeIsPassword bool, email, password string) string {
	if !authTypeIsPassword {
		return defaultSessionKey
	}

	return fmt.Sprintf("%s\n%s", email, password)
}

func buildPayloadFromMessage(msg *login_proto_messages.LoginResponse, request models.RequestPayload) models.ResponsePayload {
	return models.ResponsePayload{
		DeviceCookie: request.DeviceCookie,
		LoginEmail:   request.Email,
		PlayData: models.PlayData{
			Worlds:     models.LoadWorldsFromMessage(msg.PlayData.Worlds),
			Characters: models.LoadCharactersFromMessage(msg.PlayData.Characters),
		},
		Session: models.LoadSessionFromMessage(msg.GetSession()),
	}
}

func buildErrorPayloadFromMessage(msg *login_proto_messages.LoginResponse) models.LoginErrorPayload {
	return models.LoginErrorPayload{
		ErrorCode:    int(msg.Error.Code),
		ErrorMessage: msg.Error.Message,
	}
}

func buildTemporaryErrorPayload() models.LoginErrorPayload {
	return models.LoginErrorPayload{
		ErrorCode:    temporaryErrorCode,
		ErrorMessage: temporaryErrorMessage,
	}
}

func buildErrorPayloadFromPublicError(err *serviceerrors.PublicError) models.LoginErrorPayload {
	return models.LoginErrorPayload{
		ErrorCode:    err.Code,
		ErrorMessage: serviceerrors.MessageWithHint(err),
	}
}

func writePublicError(c *gin.Context, err *serviceerrors.PublicError) {
	if err.Cause != nil {
		logger.Error(err)
	}
	c.JSON(http.StatusOK, buildErrorPayloadFromPublicError(err))
}

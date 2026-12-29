package api

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/opentibiabr/login-server/src/configs"
	grpc_login_server "github.com/opentibiabr/login-server/src/grpc"
	"github.com/opentibiabr/login-server/src/grpc/login_proto_messages"
	"github.com/opentibiabr/login-server/src/serviceerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testOrigin       = "http://localhost:4300"
	testSecureOrigin = "https://play.example.invalid"
	testToken        = "dG9rZW4tb2YtdGhlLXdlYnNpdGU"
	webLoginBody     = `{"type":"login","email":"","password":""}`
	noWebSession     = `{"errorCode":21,"errorMessage":"No website session"}`
)

type webLogin struct {
	configured string
	authType   string
	origin     string
	cookies    string
	body       string
}

func usableWebLogin() webLogin {
	return webLogin{configured: testOrigin, authType: "session", origin: testOrigin, cookies: "ots_session=" + testToken, body: webLoginBody}
}

func newWebLoginApi(t *testing.T, login webLogin) (*Api, sqlmock.Sqlmock) {
	t.Helper()
	serverPath := t.TempDir()
	config := "serverName = \"OTS\"\nauthType = \"" + login.authType + "\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(serverPath, "config.lua"), []byte(config), 0o600))
	t.Setenv("SERVER_PATH", serverPath)
	t.Setenv("SERVER_NAME", "OTS")
	t.Setenv(configs.EnvLoginWebSessionOriginKey, login.configured)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, mock.ExpectationsWereMet())
		_ = db.Close()
	})
	return Initialize(configs.GetGlobalConfigs(), db), mock
}

func (login webLogin) send(api *Api) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/login.php", strings.NewReader(login.body))
	if login.origin != "" {
		request.Header.Set("Origin", login.origin)
	}
	if login.cookies != "" {
		request.Header.Set("Cookie", login.cookies)
	}
	response := httptest.NewRecorder()
	api.Router.ServeHTTP(response, request)
	return response
}

func expectWebSession(mock sqlmock.Sqlmock) *sqlmock.ExpectedQuery {
	hash := sha256.Sum256([]byte(testToken))
	return mock.ExpectQuery("FROM web_sessions INNER JOIN accounts").WithArgs(hash[:], sqlmock.AnyArg())
}

func expectAnswer(mock sqlmock.Sqlmock) {
	expectWebSession(mock).WillReturnRows(sqlmock.NewRows([]string{"id", "type", "premdays", "lastday"}).AddRow(7, 1, 0, 0))
	mock.ExpectQuery(regexp.QuoteMeta(`from players where account_id = "7" AND deletion = 0`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "level", "sex", "vocation", "looktype", "lookhead", "lookbody",
			"looklegs", "lookfeet", "lookaddons", "lastlogin"}).AddRow(1, "Mira Vale", 8, 0, 1, 136, 1, 2, 3, 4, 0, 0))
	mock.ExpectExec("INSERT INTO `account_sessions`").WithArgs(sqlmock.AnyArg(), uint32(7), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
}

func TestWebSessionLogsIn(t *testing.T) {
	secure := usableWebLogin()
	secure.configured, secure.origin, secure.cookies = testSecureOrigin, testSecureOrigin, "__Host-ots_session="+testToken
	among := usableWebLogin()
	among.cookies = "language=pl; ots_session=" + testToken + "; other=1"

	for name, login := range map[string]webLogin{"http": usableWebLogin(), "https": secure, "among other cookies": among} {
		t.Run(name, func(t *testing.T) {
			api, mock := newWebLoginApi(t, login)
			expectAnswer(mock)

			response := login.send(api)

			assert.Equal(t, http.StatusOK, response.Code)
			var payload struct {
				Session  struct{ SessionKey string }
				PlayData struct {
					Characters []struct{ Name string }
					Worlds     []struct{ Name string }
				}
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
			assert.Regexp(t, "^[0-9a-f]{64}$", payload.Session.SessionKey)
			require.Len(t, payload.PlayData.Characters, 1)
			assert.Equal(t, "Mira Vale", payload.PlayData.Characters[0].Name)
			require.Len(t, payload.PlayData.Worlds, 1)
			assert.Equal(t, "OTS", payload.PlayData.Worlds[0].Name)
		})
	}
}

// The mock fails on any query, so none of these even looks for a session.
func TestWebSessionIsNotLookedAt(t *testing.T) {
	cases := map[string]func(*webLogin){
		"feature off":                       func(login *webLogin) { login.configured = "" },
		"setting is no origin":              func(login *webLogin) { login.configured = testOrigin + "/play/" },
		"no Origin":                         func(login *webLogin) { login.origin = "" },
		"Origin null":                       func(login *webLogin) { login.origin = "null" },
		"Origin of another host":            func(login *webLogin) { login.origin = "http://evil.example" },
		"Origin of another port":            func(login *webLogin) { login.origin = "http://localhost:4200" },
		"Origin of another scheme":          func(login *webLogin) { login.origin = "https://localhost:4300" },
		"Origin that only starts the same":  func(login *webLogin) { login.origin = testOrigin + ".evil.example" },
		"authType password":                 func(login *webLogin) { login.authType = "password" },
		"authType missing":                  func(login *webLogin) { login.authType = "" },
		"no cookie":                         func(login *webLogin) { login.cookies = "" },
		"empty cookie":                      func(login *webLogin) { login.cookies = "ots_session=" },
		"another cookie":                    func(login *webLogin) { login.cookies = "session=" + testToken },
		"cookie of https on an http origin": func(login *webLogin) { login.cookies = "__Host-ots_session=" + testToken },
		"cookie of http on an https origin": func(login *webLogin) {
			login.configured, login.origin = testSecureOrigin, testSecureOrigin
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			login := usableWebLogin()
			change(&login)
			api, _ := newWebLoginApi(t, login)

			response := login.send(api)

			assert.Equal(t, http.StatusOK, response.Code)
			assert.JSONEq(t, noWebSession, response.Body.String())
		})
	}
}

func TestWebSessionThatIsNotUsable(t *testing.T) {
	api, mock := newWebLoginApi(t, usableWebLogin())
	expectWebSession(mock).WillReturnRows(sqlmock.NewRows([]string{"id", "type", "premdays", "lastday"}))

	assert.JSONEq(t, noWebSession, usableWebLogin().send(api).Body.String())
}

func TestWebSessionWithoutServerPathFollowsTheSessionKeys(t *testing.T) {
	login := usableWebLogin()
	api, _ := newWebLoginApi(t, login)
	assert.Equal(t, testOrigin, api.WebSessionOrigin)

	t.Setenv("SERVER_PATH", "")
	assert.Equal(t, testOrigin, Initialize(configs.GetGlobalConfigs(), nil).WebSessionOrigin)
}

func TestWebSessionRefusedLikeAPasswordWhenTheWorldIsMisconfigured(t *testing.T) {
	login := usableWebLogin()
	api, mock := newWebLoginApi(t, login)
	expectWebSession(mock).WillReturnRows(sqlmock.NewRows([]string{"id", "type", "premdays", "lastday"}).AddRow(7, 1, 0, 0))
	t.Setenv("SERVER_NAME", "Another world")

	assert.Contains(t, login.send(api).Body.String(), "SERVER_NAME_MISMATCH")
}

func TestPasswordLoginIgnoresTheWebSession(t *testing.T) {
	for name, body := range map[string]string{
		"both given":       `{"type":"login","email":"player@example.invalid","password":"wrong"}`,
		"no password":      `{"type":"login","email":"player@example.invalid","password":""}`,
		"no email":         `{"type":"login","email":"","password":"wrong"}`,
		"blank, not empty": `{"type":"login","email":" ","password":""}`,
	} {
		t.Run(name, func(t *testing.T) {
			login := usableWebLogin()
			login.body = body
			api, _ := newWebLoginApi(t, login)
			api.GrpcConnection = newInMemoryLoginClient(t, &testLoginService{response: &login_proto_messages.LoginResponse{
				Error: &login_proto_messages.Error{Code: serviceerrors.CodeInvalidCredentials, Message: "refused by the password check"},
			}})

			assert.JSONEq(t, `{"errorCode":3,"errorMessage":"refused by the password check"}`, login.send(api).Body.String())
		})
	}
}

func TestWebSessionLoginsCountForTheRateLimit(t *testing.T) {
	t.Setenv(configs.EnvRateLimiterBurstKey, "2")
	t.Setenv(configs.EnvRateLimiterRateKey, "1")
	login := usableWebLogin()
	login.cookies = ""
	api, _ := newWebLoginApi(t, login)

	assert.Equal(t, http.StatusOK, login.send(api).Code)
	assert.Equal(t, http.StatusOK, login.send(api).Code)
	assert.Equal(t, http.StatusTooManyRequests, login.send(api).Code)
}

func TestCookiesAreGoneBeforeAnythingCanPrintThem(t *testing.T) {
	login := usableWebLogin()
	api, _ := newWebLoginApi(t, login)
	var seen http.Header
	api.Router.POST("/after", func(c *gin.Context) { seen = c.Request.Header.Clone() })

	request := httptest.NewRequest(http.MethodPost, "/after", nil)
	request.Header.Set("Origin", testOrigin)
	request.Header.Set("Cookie", "ots_session="+testToken)
	api.Router.ServeHTTP(httptest.NewRecorder(), request)

	require.NotNil(t, seen)
	assert.Empty(t, seen.Get("Cookie"))
}

// The gRPC service offers the login by password and nothing else.
func TestGrpcServiceHasNoLoginWithoutAPassword(t *testing.T) {
	require.Len(t, login_proto_messages.LoginService_ServiceDesc.Methods, 1)
	assert.Equal(t, "Login", login_proto_messages.LoginService_ServiceDesc.Methods[0].MethodName)

	db, _, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	client := login_proto_messages.NewLoginServiceClient(newInMemoryLoginClient(t, grpc_login_server.Initialize(db)))
	res, err := client.Login(t.Context(), &login_proto_messages.LoginRequest{})
	require.NoError(t, err)
	assert.Equal(t, uint32(serviceerrors.CodeInvalidCredentials), res.GetError().GetCode())
}

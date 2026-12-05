package grpc_login_server

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/opentibiabr/login-server/src/grpc/login_proto_messages"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const configFixturePassword = "$argon2id$v=19$m=19456,t=2,p=1$TTNWdy9DOVcwVk5ISTFOTg$YEpzDGgMg4xBoYHgC58SVkZP+svlUAq8+sp3yXoCFcY"

// The server configuration is read on every login. Losing it after a good read must not stop logins.
func TestLoginKeepsWorkingWhenTheServerConfigStopsBeingReadable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.lua")
	require.NoError(t, os.WriteFile(path, []byte("serverName = \"Config fixture\"\n"), 0o600))
	t.Setenv("SERVER_PATH", dir)
	t.Setenv("SERVER_NAME", "Config fixture")
	t.Setenv("LOGIN_FREE_PREMIUM", "")

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ls := &GrpcServer{DB: db}

	login := func() *login_proto_messages.LoginResponse {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, type, premdays, lastday, password FROM accounts")).
			WillReturnRows(sqlmock.NewRows([]string{"id", "type", "premdays", "lastday", "password"}).
				AddRow(7, 1, 0, 0, configFixturePassword))
		mock.ExpectQuery("SELECT id, name, level, sex, vocation").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "level", "sex", "vocation", "looktype", "lookhead", "lookbody", "looklegs", "lookfeet", "lookaddons", "lastlogin"}))
		mock.ExpectExec("INSERT INTO `account_sessions`").WillReturnResult(sqlmock.NewResult(1, 1))
		response, err := ls.Login(context.Background(), &login_proto_messages.LoginRequest{Email: "player@example.invalid", Password: "test"})
		require.NoError(t, err)
		return response
	}
	require.Nil(t, login().GetError())

	require.NoError(t, os.Remove(path))
	response := login()

	assert.Nil(t, response.GetError())
	assert.NotNil(t, response.GetSession())
	assert.NoError(t, mock.ExpectationsWereMet())
}

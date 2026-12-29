package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/opentibiabr/login-server/src/logger"
	"github.com/opentibiabr/login-server/src/serviceerrors"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const webToken = "dG9rZW4tb2YtdGhlLXdlYnNpdGU"

func webSessionRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "type", "premdays", "lastday"})
}

func assertPublicCode(t *testing.T, code int, err error) {
	t.Helper()
	publicErr, ok := serviceerrors.FromError(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, code, publicErr.Code)
}

func TestWebSessionWithoutATokenAsksNothing(t *testing.T) {
	db, _ := newMockDB(t)
	_, err := LoadAccountByWebSession(context.Background(), db, "", testIP)
	assertPublicCode(t, serviceerrors.CodeNoWebSession, err)
}

func TestWebSessionThatCannotBeReadWarnsOnce(t *testing.T) {
	for name, number := range map[string]uint16{"no table": 1146, "no right to the table": 1142, "no right to a column": 1143} {
		t.Run(name, func(t *testing.T) {
			webSessionsUnreadable.Store(false)
			logFile := t.TempDir() + "/log.txt"
			logger.Init(logrus.InfoLevel, logFile)
			t.Cleanup(func() { logger.Init(logrus.InfoLevel) })
			db, mock := newMockDB(t)

			for range 3 {
				mock.ExpectQuery("FROM web_sessions").WillReturnError(&mysqlDriver.MySQLError{Number: number, Message: "refused"})
				_, err := LoadAccountByWebSession(context.Background(), db, webToken, testIP)
				assertPublicCode(t, serviceerrors.CodeNoWebSession, err)
			}

			written, err := os.ReadFile(logFile)
			require.NoError(t, err)
			assert.Equal(t, 1, bytes.Count(written, []byte("sessions of the website cannot be read")), "%s", written)
			assert.NotContains(t, string(written), webToken)
		})
	}
}

func TestWebSessionWithTheDatabaseAwayIsAnError(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery("FROM web_sessions").WillReturnError(errors.New("dial tcp: connection refused"))
	_, err := LoadAccountByWebSession(context.Background(), db, webToken, testIP)
	assertPublicCode(t, serviceerrors.CodeDatabaseUnavailable, err)
}

func TestWebSessionIsLockedAndNotUnlockedWithTheAccount(t *testing.T) {
	db, mock := newMockDB(t)
	key := accountFailureKey(7, testIP)
	t.Cleanup(func() { loginFailures.Reset(key) })
	for range maxLoginFailures {
		loginFailures.Fail(key)
	}
	mock.ExpectQuery("FROM web_sessions").WillReturnRows(webSessionRows().AddRow(7, 1, 0, 0))
	_, err := LoadAccountByWebSession(context.Background(), db, webToken, testIP)
	assertPublicCode(t, serviceerrors.CodeTooManyLoginAttempts, err)

	mock.ExpectQuery("FROM web_sessions").WillReturnRows(webSessionRows().AddRow(7, 1, 0, 0))
	acc, err := LoadAccountByWebSession(context.Background(), db, webToken, otherIP)
	require.NoError(t, err)
	assert.Equal(t, uint32(7), acc.ID)
	assert.True(t, loginFailures.Blocked(key))
}

// The conditions are the query's, which only a database can answer: LOGIN_TEST_DSN names an empty one of MariaDB,
// `ots:ots@tcp(127.0.0.1:3307)/ots_login` in the workspace. The tables are temporary.
func TestWebSessionConditionsOnADatabase(t *testing.T) {
	dsn := os.Getenv("LOGIN_TEST_DSN")
	if dsn == "" {
		t.Skip("LOGIN_TEST_DSN is not set")
	}
	db, err := sql.Open("mysql", dsn)
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)

	const stored = "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$a2V5"
	now := time.Now().Unix()
	execute := func(statement string, args ...any) {
		t.Helper()
		_, err := db.Exec(statement, args...)
		require.NoError(t, err)
	}
	execute("CREATE TEMPORARY TABLE accounts (id int unsigned PRIMARY KEY, type int, premdays int, lastday int unsigned, password text)")
	execute(`CREATE TEMPORARY TABLE web_sessions (token_hash binary(32) PRIMARY KEY, account_id int unsigned NOT NULL,
		password_digest binary(32) NOT NULL, expires_at bigint unsigned NOT NULL)`)
	token, digest := sha256.Sum256([]byte(webToken)), sha256.Sum256([]byte(stored))

	cases := []struct {
		name      string
		password  string
		expiresAt int64
		token     string
		found     bool
	}{
		{"all as it should be", stored, now + 60, webToken, true},
		{"expired", stored, now - 1, webToken, false},
		{"expires this second", stored, now, webToken, false},
		{"password changed since", stored + "x", now + 60, webToken, false},
		{"another token", stored, now + 60, webToken + "x", false},
		{"the hash instead of the token", stored, now + 60, string(token[:]), false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			execute("DELETE FROM accounts")
			execute("DELETE FROM web_sessions")
			execute("INSERT INTO accounts VALUES (6, 1, 0, 0, ?), (7, 1, 3, 99, ?)", stored, tt.password)
			execute("INSERT INTO web_sessions VALUES (?, 7, ?, ?)", token[:], digest[:], tt.expiresAt)

			acc, err := LoadAccountByWebSession(context.Background(), db, tt.token, testIP)
			if !tt.found {
				assertPublicCode(t, serviceerrors.CodeNoWebSession, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, &Account{ID: 7, Type: 1, PremDays: 3, LastDay: 99}, acc)
		})
	}
}

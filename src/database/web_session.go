package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/opentibiabr/login-server/src/logger"
	"github.com/opentibiabr/login-server/src/serviceerrors"
)

// The same as ots-web demands of a session (findSession in apps/api/src/auth/sessions.queries.ts):
// the digest ends it when the password changes, wherever that happens.
const selectWebSessionStatement = "SELECT accounts.id, accounts.type, accounts.premdays, accounts.lastday" +
	" FROM web_sessions INNER JOIN accounts ON accounts.id = web_sessions.account_id" +
	" WHERE web_sessions.token_hash = ? AND web_sessions.expires_at > ?" +
	" AND web_sessions.password_digest = UNHEX(SHA2(accounts.password, 256))"

var webSessionsUnreadable atomic.Bool

// LoadAccountByWebSession finds the account that is logged in on the website with this token.
func LoadAccountByWebSession(ctx context.Context, db *sql.DB, token string, ip string) (*Account, error) {
	if token == "" {
		return nil, serviceerrors.NoWebSession()
	}
	if db == nil {
		return nil, serviceerrors.LoginService(
			serviceerrors.CodeDatabaseUnavailable,
			"DATABASE_UNAVAILABLE",
			errors.New("database connection is nil"),
		)
	}

	hash := sha256.Sum256([]byte(token))
	var acc Account
	err := db.QueryRowContext(ctx, selectWebSessionStatement, hash[:], time.Now().Unix()).
		Scan(&acc.ID, &acc.Type, &acc.PremDays, &acc.LastDay)
	switch {
	case err == nil:
	case errors.Is(err, sql.ErrNoRows):
		return nil, serviceerrors.NoWebSession()
	case isUnreadableTable(err):
		if webSessionsUnreadable.CompareAndSwap(false, true) {
			logger.Warn(fmt.Sprintf("the sessions of the website cannot be read, nobody is logged in with one: %v", err))
		}
		return nil, serviceerrors.NoWebSession()
	default:
		return nil, classifyAuthenticationError(err)
	}

	// Not reset by a session: whoever holds one could go on guessing the password for ever.
	if loginFailures.Blocked(accountFailureKey(acc.ID, failureSource(ip))) {
		return nil, serviceerrors.TooManyLoginAttempts(loginFailureWindow)
	}
	return &acc, nil
}

// No such table, no right to the table or to one of its columns, no such column.
func isUnreadableTable(err error) bool {
	var mysqlErr *mysqlDriver.MySQLError
	if !errors.As(err, &mysqlErr) {
		return false
	}
	switch mysqlErr.Number {
	case 1146, 1142, 1143, 1054:
		return true
	}
	return false
}

package grpc_login_server

import (
	"context"
	"database/sql"

	"github.com/opentibiabr/login-server/src/database"
	"github.com/opentibiabr/login-server/src/grpc/login_proto_messages"
)

// LoginWithWebSession is no method of the gRPC service on purpose: the checks of the browser's request are made in
// this process, and whoever reaches the gRPC port must not get in without a password.
func LoginWithWebSession(ctx context.Context, db *sql.DB, token string, ip string) *login_proto_messages.LoginResponse {
	acc, err := database.LoadAccountByWebSession(ctx, db, token, ip)
	if err != nil {
		return buildLoginErrorResponse(err, false)
	}
	return answerLogin(ctx, db, acc)
}

// Package database provides functionalities for interacting with the database of the system,
// including operations to fetch and update data about boosted creatures and bosses. This package
// encapsulates all SQL queries and data manipulations, making maintenance and future development
// easier.
package database

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/opentibiabr/login-server/src/logger"
	"github.com/opentibiabr/login-server/src/serviceerrors"
)

func loadBoostedCreatureRaceID(db *sql.DB) (uint32, error) {
	if db == nil {
		return 0, errors.New("database connection is nil")
	}

	var creatureRaceID uint32
	if err := db.QueryRow("SELECT raceid FROM boosted_creature LIMIT 1").Scan(&creatureRaceID); err != nil {
		logger.Debug(fmt.Sprintf("Failed to load boosted creature data: %s", err.Error()))
		return 0, err
	}

	return creatureRaceID, nil
}

// HandleBoostedCreature answers with the race ID of today's boosted creature and keeps the last one
// in creatureRaceID, to log a change once.
func HandleBoostedCreature(c *gin.Context, db *sql.DB, creatureRaceID *uint32) {
	currentCreatureID, err := loadBoostedCreatureRaceID(db)
	if err != nil {
		writeServiceError(c, serviceerrors.GameData(
			serviceerrors.CodeBoostedDataUnavailable,
			"BOOSTED_DATA_UNAVAILABLE",
			err,
		))
		return
	}

	if *creatureRaceID != currentCreatureID {
		logger.Info(fmt.Sprintf("Updating creatureid: '%d' due to change detected", currentCreatureID))
		*creatureRaceID = currentCreatureID
	}

	c.JSON(http.StatusOK, gin.H{
		"boostedcreature": true,
		"creatureraceid":  currentCreatureID,
		// The game server has no boosted boss. Clients read the field, and 0 is no race.
		"bossraceid": 0,
	})
}

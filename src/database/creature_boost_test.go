package database

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// sqlmock fails every query that is not expected, so this also proves boosted_boss is never read:
// an empty or missing table must not cost the client its boosted creature.
func TestHandleBoostedCreatureNeedsNoBoostedBoss(t *testing.T) {
	db, mock, err := sqlmock.New()
	assert.Nil(t, err)
	defer db.Close()
	mock.ExpectQuery(`^SELECT raceid FROM boosted_creature LIMIT 1$`).
		WillReturnRows(sqlmock.NewRows([]string{"raceid"}).AddRow("56"))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	var creatureRaceID uint32
	HandleBoostedCreature(context, db, &creatureRaceID)

	var response map[string]any
	assert.Nil(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, map[string]any{"boostedcreature": true, "creatureraceid": 56.0, "bossraceid": 0.0}, response)
	assert.Equal(t, uint32(56), creatureRaceID)
	assert.Nil(t, mock.ExpectationsWereMet())
}

func TestHandleBoostedCreatureReportsAMissingCreature(t *testing.T) {
	db, mock, err := sqlmock.New()
	assert.Nil(t, err)
	defer db.Close()
	mock.ExpectQuery(`boosted_creature`).WillReturnRows(sqlmock.NewRows([]string{"raceid"}))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	var creatureRaceID uint32
	HandleBoostedCreature(context, db, &creatureRaceID)

	assert.Contains(t, recorder.Body.String(), "errorMessage")
	assert.NotContains(t, recorder.Body.String(), "creatureraceid")
}

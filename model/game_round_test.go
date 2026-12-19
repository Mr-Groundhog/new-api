package model

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/gamecore"
	"github.com/QuantumNous/new-api/pkg/starpinball"
	"github.com/QuantumNous/new-api/pkg/vaultdive"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

type gameRoundBeforeReplay struct {
	Id          int    `gorm:"primaryKey;autoIncrement"`                                                                                // Database-generated primary key.
	RoundId     string `gorm:"type:varchar(32);not null;uniqueIndex"`                                                                   // Public round identifier, unique across rounds.
	UserId      int    `gorm:"not null;uniqueIndex:ux_coin_capture_user_day"`                                                           // Player identifier in the daily attempt constraint.
	GameDay     string `gorm:"type:varchar(10);not null;uniqueIndex:ux_coin_capture_user_day;index:idx_game_round_game_day,priority:2"` // Shanghai date of the reserved attempt.
	GameKey     string `gorm:"type:varchar(32);not null;default:coin_capture;index:idx_game_round_game_day,priority:1"`                 // Selected game or the legacy default.
	DisplayName string `gorm:"type:varchar(128);not null"`                                                                              // Player display name snapshot.
	Status      int    `gorm:"not null;index:idx_coin_capture_pending,priority:1;index:idx_coin_capture_ranking,priority:1"`            // Playing or settled state.
	State       string `gorm:"type:text;not null"`                                                                                      // Initial game state retained until settlement.
	Score       int    `gorm:"not null;index:idx_coin_capture_ranking,priority:2"`                                                      // Authoritative final score.
	RewardCents int    `gorm:"not null"`                                                                                                // Reward amount in cents.
	Quota       int    `gorm:"type:bigint;not null"`                                                                                    // Internal quota credited by settlement.
	TopUpId     int    `gorm:"not null"`                                                                                                // Legacy payment-order reference.
	StartedAt   int64  `gorm:"bigint;not null;index:idx_coin_capture_pending,priority:2"`                                               // Server start time in Unix milliseconds.
	SettledAt   int64  `gorm:"bigint;not null"`                                                                                         // Server settlement time in Unix milliseconds.
	Sequence    int64  `gorm:"bigint;not null"`                                                                                         // Accepted action count.
	Revision    int64  `gorm:"bigint;not null"`                                                                                         // Compare-and-swap revision.
	LastInputAt int64  `gorm:"bigint;not null"`                                                                                         // Legacy last-sync timestamp.
}

func (gameRoundBeforeReplay) TableName() string { return "coin_capture_rounds" }

func createGameTestUser(t *testing.T) User {
	t.Helper()
	user := User{
		Username:    "game-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       1000,
		AffCode:     "game-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func nearestVaultLootMovement(game *vaultdive.Game) gamecore.Movement {
	nearest := game.Layers[0].Loots[0]
	nearestDistance := math.Hypot(
		nearest.X-game.Player.X,
		nearest.Y-game.Player.Y,
	)
	for _, loot := range game.Layers[0].Loots[1:] {
		distance := math.Hypot(loot.X-game.Player.X, loot.Y-game.Player.Y)
		if distance < nearestDistance {
			nearest = loot
			nearestDistance = distance
		}
	}
	return gamecore.Movement{ElapsedMS: 0, X: nearest.X, Y: nearest.Y}
}

func TestGameRoundUsesOneDailyAttemptAcrossGames(t *testing.T) {
	truncateTables(t)
	user := createGameTestUser(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, shanghaiLocation)

	view, err := StartGameRound(user.Id, GameKeyCoinCapture, now)
	require.NoError(t, err)
	require.NotNil(t, view.Round)
	assert.Equal(t, GameKeyCoinCapture, view.Round.GameKey)
	assert.ElementsMatch(t, []string{GameKeyCoinCapture, GameKeyVaultDive, GameKeyStarPinball}, view.Games)
	roundID := view.Round.RoundId

	duplicate, err := StartGameRound(user.Id, GameKeyCoinCapture, now.Add(time.Minute))
	require.NoError(t, err)
	require.NotNil(t, duplicate.Round)
	assert.Equal(t, roundID, duplicate.Round.RoundId)

	_, err = StartGameRound(user.Id, GameKeyVaultDive, now.Add(2*time.Minute))
	assert.ErrorIs(t, err, ErrGameAlreadySelected)
	_, err = StartGameRound(user.Id, GameKeyStarPinball, now.Add(3*time.Minute))
	assert.ErrorIs(t, err, ErrGameAlreadySelected)

	var count int64
	require.NoError(t, DB.Model(&GameRound{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func useGameRoundDatabase(t *testing.T, dialect string, upgrade bool) {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(":memory:")
	case "mysql":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		driver = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
	}
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "pinball_round_test_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB, previousLogDB := DB, LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		initCol()
		assert.NoError(t, sqlDB.Close())
	})
	require.False(t, db.Migrator().HasTable(&GameRound{}), "use an isolated test database without existing game rounds")
	t.Cleanup(func() {
		assert.NoError(t, db.Migrator().DropTable(&Log{}, &GameRound{}, &User{}))
	})
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
	initCol()
	var before []GameRound
	var legacy []gameRoundBeforeReplay
	if upgrade {
		require.NoError(t, db.AutoMigrate(&User{}, &gameRoundBeforeReplay{}, &Log{}))
		user := createGameTestUser(t)
		state, err := common.Marshal(starpinball.NewGame("2026-12-11"))
		require.NoError(t, err)
		legacy = []gameRoundBeforeReplay{
			{RoundId: "legacy-playing", UserId: user.Id, GameDay: "2026-12-11", GameKey: GameKeyStarPinball, DisplayName: "Legacy player", Status: GamePlaying, State: string(state), StartedAt: 1_797_000_000_000, LastInputAt: 1_797_000_000_000},
			{RoundId: "legacy-settled", UserId: user.Id, GameDay: "2026-12-10", GameKey: GameKeyStarPinball, DisplayName: "Legacy winner", Status: GameSettled, Score: 4000, RewardCents: 400, Quota: 2_000_000, StartedAt: 1_796_900_000_000, SettledAt: 1_796_900_030_000, Sequence: 21, Revision: 1, LastInputAt: 1_796_900_000_000},
		}
		require.NoError(t, db.Create(&legacy).Error)
		require.NoError(t, db.Order("id").Find(&before).Error)
	}
	for range 2 {
		require.NoError(t, db.AutoMigrate(&User{}, &GameRound{}, &Log{}))
	}
	if upgrade {
		var after []GameRound
		require.NoError(t, db.Order("id").Find(&after).Error)
		assert.Equal(t, before, after)
		duplicate := legacy[0]
		duplicate.Id = 0
		duplicate.RoundId = "duplicate-daily-attempt"
		duplicates := db.Session(&gorm.Session{Logger: db.Logger.LogMode(gormlogger.Silent)})
		assert.Error(t, duplicates.Create(&duplicate).Error)
		duplicate.RoundId = legacy[1].RoundId
		duplicate.GameDay = "2026-12-09"
		assert.Error(t, duplicates.Create(&duplicate).Error)
	}
	versionQuery := "SELECT version()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database version: %s", version)
}

func TestStarPinballRoundDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		for _, upgrade := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/upgrade=%v", dialect, upgrade), func(t *testing.T) {
				useGameRoundDatabase(t, dialect, upgrade)
				t.Run("random maps persist and settle once", testStarPinballPerRoundMap)
				for _, scenario := range []struct {
					name       string
					earlyClear bool
					legacy     bool
					lateMS     int64
				}{
					{name: "deadline includes network grace"},
					{name: "late settlement cannot grant rewards", lateMS: 1},
					{name: "early clear includes network grace", earlyClear: true},
					{name: "early clear cannot extend the submission window", earlyClear: true, lateMS: 1},
					{name: "saved 50-second round includes network grace", legacy: true},
					{name: "saved 50-second round cannot settle late", legacy: true, lateMS: 1},
				} {
					t.Run(scenario.name, func(t *testing.T) {
						user := createGameTestUser(t)
						now := time.Date(2026, 12, 12, 10, 0, 0, 0, shanghaiLocation)
						game := starpinball.NewGame("settlement-window-fixture")
						trace := []gamecore.Movement{{Y: -1000}}
						if scenario.earlyClear {
							for index := range game.Stages {
								game.Stages[index].Portals = nil
								game.Stages[index].Groups = []starpinball.Constellation{{
									Center: starpinball.Point{X: 360, Y: 746},
									Stars: [5]starpinball.Point{
										{X: 360, Y: 766}, {X: 360, Y: 756}, {X: 360, Y: 746},
										{X: 360, Y: 736}, {X: 360, Y: 726},
									},
								}}
							}
							trace = append(trace, gamecore.Movement{ElapsedMS: 400, Y: -1000}, gamecore.Movement{ElapsedMS: 800, Y: -1000})
						}
						if scenario.legacy {
							for index, endMS := range []int64{14_000, 30_000, 50_000} {
								game.Stages[index].EndMS = endMS
								game.Stages[index].LimitMS = 0
							}
						}
						score, elapsedMS, err := game.Replay(trace)
						require.NoError(t, err)
						require.Positive(t, score)
						state, err := common.Marshal(game)
						require.NoError(t, err)
						round := GameRound{
							RoundId: common.GetRandomString(26), UserId: user.Id, GameDay: "2026-12-12",
							GameKey: GameKeyStarPinball, DisplayName: "Player", Status: GamePlaying,
							State: string(state), StartedAt: now.UnixMilli(), LastInputAt: now.UnixMilli(),
						}
						require.NoError(t, DB.Create(&round).Error)
						settled, err := SettleGameRound(user.Id, round.RoundId, trace, now.Add(time.Duration(elapsedMS+15_000+scenario.lateMS)*time.Millisecond))
						var stored GameRound
						require.NoError(t, DB.First(&stored, round.Id).Error)
						var credited User
						require.NoError(t, DB.First(&credited, user.Id).Error)
						if scenario.lateMS > 0 {
							require.ErrorIs(t, err, ErrGameExpired)
							assert.Equal(t, round, stored)
							assert.Equal(t, user.Quota, credited.Quota)
							var logCount int64
							require.NoError(t, LOG_DB.Model(&Log{}).Where("user_id = ?", user.Id).Count(&logCount).Error)
							assert.Zero(t, logCount)
							return
						}
						require.NoError(t, err)
						require.NotNil(t, settled.Round)
						assert.Equal(t, score, settled.Round.Score)
						assert.Equal(t, GameSettled, stored.Status)
						assert.Equal(t, user.Quota+stored.Quota, credited.Quota)
						var replay StarPinballReplay
						require.NoError(t, common.UnmarshalJsonStr(stored.ReplayData, &replay))
						assert.Equal(t, 2, replay.Version)
						assert.Equal(t, trace, replay.Movements)
						assert.JSONEq(t, round.State, string(replay.InitialState))
						assert.Zero(t, replay.HiddenScore)
						assert.Empty(t, replay.HiddenHits)
						require.NotNil(t, settled.Settlement)
						assert.Zero(t, settled.Settlement.HiddenScore)
						assert.Empty(t, settled.Settlement.HiddenHits)
						var restored starpinball.Game
						require.NoError(t, common.Unmarshal(replay.InitialState, &restored))
						replayedScore, replayedMS, err := restored.Replay(replay.Movements)
						require.NoError(t, err)
						assert.Equal(t, stored.Score, replayedScore)
						assert.Equal(t, replay.Score, replayedScore)
						assert.Equal(t, elapsedMS, replayedMS)
						assert.Equal(t, replay.ElapsedMS, replayedMS)
						repeated, err := SettleGameRound(user.Id, round.RoundId, nil, now.Add(2*time.Minute))
						require.NoError(t, err)
						assert.Equal(t, stored.Score, repeated.Round.Score)
						assert.Equal(t, stored.Quota, repeated.Round.Quota)
						assert.Equal(t, stored.ReplayData, repeated.Round.ReplayData)
					})
				}
			})
		}
	}
}

func TestStarPinballSettlesHiddenBonusesAsNormalScore(t *testing.T) {
	truncateTables(t)
	user := createGameTestUser(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, shanghaiLocation)
	view, err := StartGameRound(user.Id, GameKeyStarPinball, now)
	require.NoError(t, err)

	values := []int{1000, 300, 300}
	hiddenPoints := []int{333, 222, 444}
	game := starpinball.Game{}
	for index := range game.Stages {
		stars := [5]starpinball.Point{}
		for star := range stars {
			stars[star] = starpinball.Point{X: 360, Y: 800}
		}
		game.Stages[index] = starpinball.Stage{
			EndMS:   int64(1000 * (index + 1)),
			LimitMS: 1000,
			Value:   values[index],
			Groups: []starpinball.Constellation{{
				Center: starpinball.Point{X: 360, Y: 800},
				Stars:  stars,
			}},
			Portals:     []starpinball.Point{},
			HiddenStars: []starpinball.HiddenStar{{X: 360, Y: 800, Points: hiddenPoints[index]}},
		}
	}
	state, err := common.Marshal(game)
	require.NoError(t, err)
	require.NoError(t, DB.Model(&GameRound{}).Where("id = ?", view.Round.Id).Update("state", string(state)).Error)

	trace := []gamecore.Movement{
		{ElapsedMS: 0, Y: -1000},
		{ElapsedMS: 240, Y: -1000},
		{ElapsedMS: 480, Y: -1000},
	}
	settled, err := SettleGameRound(user.Id, view.Round.RoundId, trace, now.Add(time.Second))
	require.NoError(t, err)
	require.NotNil(t, settled.Round)
	assert.Equal(t, 8999, settled.Round.Score)
	assert.Equal(t, 899, settled.Round.RewardCents)
	assert.Equal(t, 8999, starpinball.MaxScore)
	assert.Equal(t, 899, settled.Round.Score/10)

	var replay StarPinballReplay
	require.NoError(t, common.UnmarshalJsonStr(settled.Round.ReplayData, &replay))
	assert.Equal(t, 8999, replay.Score)
	assert.Equal(t, 2, replay.Version)
	assert.Equal(t, 999, replay.HiddenScore)
	expectedHits := []starpinball.HiddenStarHit{
		{Stage: 1, Points: 333},
		{Stage: 2, Points: 222},
		{Stage: 3, Points: 444},
	}
	assert.Equal(t, expectedHits, replay.HiddenHits)
	require.NotNil(t, settled.Settlement)
	assert.Equal(t, 999, settled.Settlement.HiddenScore)
	assert.Equal(t, expectedHits, settled.Settlement.HiddenHits)

	today, err := GetGameToday(user.Id, now.Add(2*time.Second))
	require.NoError(t, err)
	require.NotNil(t, today.Settlement)
	assert.Equal(t, settled.Settlement, today.Settlement)

	duplicate, err := SettleGameRound(user.Id, view.Round.RoundId, nil, now.Add(2*time.Second))
	require.NoError(t, err)
	require.NotNil(t, duplicate.Settlement)
	assert.Equal(t, settled.Settlement, duplicate.Settlement)

	payload, err := common.Marshal(settled)
	require.NoError(t, err)
	assert.Contains(t, string(payload), `"hidden_score":999`)
	assert.Contains(t, string(payload), `"hidden_hits":[{"stage":1,"points":333},{"stage":2,"points":222},{"stage":3,"points":444}]`)
	assert.NotContains(t, string(payload), `"movements"`)
	assert.NotContains(t, string(payload), `"replay_data"`)

	legacyReplay, err := common.Marshal(StarPinballReplay{
		Version: 1, InitialState: replay.InitialState, Movements: replay.Movements,
		Score: replay.Score, ElapsedMS: replay.ElapsedMS,
	})
	require.NoError(t, err)
	require.NoError(t, DB.Model(&GameRound{}).Where("id = ?", settled.Round.Id).Update("replay_data", string(legacyReplay)).Error)
	restored, err := GetGameToday(user.Id, now.Add(3*time.Second))
	require.NoError(t, err)
	require.NotNil(t, restored.Settlement)
	assert.Equal(t, 999, restored.Settlement.HiddenScore)
	assert.Equal(t, expectedHits, restored.Settlement.HiddenHits)
}

func testStarPinballPerRoundMap(t *testing.T) {
	user := createGameTestUser(t)
	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	view, err := StartGameRound(user.Id, GameKeyStarPinball, now)
	require.NoError(t, err)
	require.NotNil(t, view.Round)
	game, ok := view.Game.(*starpinball.Game)
	require.True(t, ok)
	assert.NotEqual(t, starpinball.NewGame("2026-12-12"), game)
	otherUser := createGameTestUser(t)
	other, err := StartGameRound(otherUser.Id, GameKeyStarPinball, now)
	require.NoError(t, err)
	assert.NotEqual(t, game, other.Game)
	apiPayload, err := common.Marshal(view)
	require.NoError(t, err)
	assert.Contains(t, string(apiPayload), `"hiddenStars":[`)
	assert.Contains(t, string(apiPayload), `"points":333`)
	resumed, err := GetGameToday(user.Id, now.Add(time.Second))
	require.NoError(t, err)
	assert.Equal(t, game, resumed.Game)
	duplicateStart, err := StartGameRound(user.Id, GameKeyStarPinball, now.Add(2*time.Second))
	require.NoError(t, err)
	assert.Equal(t, view.Round.RoundId, duplicateStart.Round.RoundId)
	assert.Equal(t, view.Round.StartedAt, duplicateStart.Round.StartedAt)
	assert.Equal(t, game, duplicateStart.Game)
	_, err = StartGameRound(user.Id, GameKeyCoinCapture, now.Add(time.Second))
	assert.ErrorIs(t, err, ErrGameAlreadySelected)

	star := game.Stages[0].Groups[0].Stars[0]
	distance := math.Hypot(float64(star.X-360), float64(star.Y-846))
	aim := math.Round(float64(star.X-360) * 1000 / distance)
	trace := []gamecore.Movement{{X: aim, Y: -math.Round(math.Sqrt(1_000_000 - aim*aim))}}
	_, err = SettleGameRound(user.Id, view.Round.RoundId, trace, now.Add(29*time.Second))
	assert.ErrorIs(t, err, ErrGameNotFinished)
	_, err = SettleGameRound(user.Id, view.Round.RoundId, []gamecore.Movement{{X: 8000}}, now.Add(30*time.Second))
	assert.ErrorIs(t, err, ErrGameInput)
	settled, err := SettleGameRound(user.Id, view.Round.RoundId, trace, now.Add(30*time.Second))
	require.NoError(t, err)
	require.NotNil(t, settled.Round)
	assert.Positive(t, settled.Round.Score)
	assert.LessOrEqual(t, settled.Round.Score, starpinball.MaxScore)
	assert.Equal(t, settled.Round.Score/10, settled.Round.RewardCents)
	assert.Empty(t, settled.Round.State)
	assert.NotEmpty(t, settled.Round.ReplayData)
	response, err := common.Marshal(settled)
	require.NoError(t, err)
	assert.NotContains(t, string(response), `"replay_data"`)
	assert.NotContains(t, string(response), `"movements"`)
	duplicate, err := SettleGameRound(user.Id, view.Round.RoundId, nil, now.Add(2*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, duplicate.Round)
	assert.Equal(t, settled.Round.Score, duplicate.Round.Score)
	var credited User
	require.NoError(t, DB.First(&credited, user.Id).Error)
	assert.Equal(t, user.Quota+settled.Round.Quota, credited.Quota)
	ranks, err := GetGameLeaderboard(GameKeyStarPinball, now)
	require.NoError(t, err)
	require.Len(t, ranks, 1)
	assert.Equal(t, settled.Round.Score, ranks[0].Score)
}

func TestSettleGameRoundRequiresTimeAndCreditsExactlyOnce(t *testing.T) {
	truncateTables(t)
	user := createGameTestUser(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, shanghaiLocation)
	view, err := StartGameRound(user.Id, GameKeyVaultDive, now)
	require.NoError(t, err)
	require.NotNil(t, view.Round)
	game, ok := view.Game.(*vaultdive.Game)
	require.True(t, ok)
	movements := []gamecore.Movement{nearestVaultLootMovement(game)}

	_, err = SettleGameRound(user.Id, view.Round.RoundId, movements, now.Add(30*time.Second))
	assert.ErrorIs(t, err, ErrGameNotFinished)

	settled, err := SettleGameRound(user.Id, view.Round.RoundId, movements, now.Add(61*time.Second))
	require.NoError(t, err)
	require.NotNil(t, settled.Round)
	assert.Equal(t, GameSettled, settled.Round.Status)
	assert.Positive(t, settled.Round.Score)
	assert.Positive(t, settled.Round.RewardCents)
	assert.Equal(t, "", settled.Round.State)

	var creditedUser User
	require.NoError(t, DB.First(&creditedUser, user.Id).Error)
	creditedQuota := creditedUser.Quota
	assert.Greater(t, creditedQuota, user.Quota)

	repeated, err := SettleGameRound(user.Id, view.Round.RoundId, nil, now.Add(62*time.Second))
	require.NoError(t, err)
	require.NotNil(t, repeated.Round)
	assert.Equal(t, settled.Round.Score, repeated.Round.Score)
	assert.Equal(t, settled.Round.Quota, repeated.Round.Quota)

	require.NoError(t, DB.First(&creditedUser, user.Id).Error)
	assert.Equal(t, creditedQuota, creditedUser.Quota)
	var logCount int64
	require.NoError(t, DB.Model(&Log{}).
		Where("user_id = ? AND type = ?", user.Id, LogTypeSystem).
		Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)
}

func TestGameLeaderboardFiltersGameAndDay(t *testing.T) {
	truncateTables(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, shanghaiLocation)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	fixtures := []GameRound{
		{RoundId: "coin-low", UserId: 101, GameDay: today, GameKey: GameKeyCoinCapture, DisplayName: "Low", Status: GameSettled, Score: 500},
		{RoundId: "coin-high", UserId: 102, GameDay: today, GameKey: GameKeyCoinCapture, DisplayName: "High", Status: GameSettled, Score: 600},
		{RoundId: "vault-only", UserId: 103, GameDay: today, GameKey: GameKeyVaultDive, DisplayName: "Vault", Status: GameSettled, Score: 700},
		{RoundId: "coin-yesterday", UserId: 104, GameDay: yesterday, GameKey: GameKeyCoinCapture, DisplayName: "Old", Status: GameSettled, Score: 900},
		{RoundId: "coin-playing", UserId: 105, GameDay: today, GameKey: GameKeyCoinCapture, DisplayName: "Playing", Status: GamePlaying, Score: 0},
	}
	require.NoError(t, DB.Create(&fixtures).Error)

	coinRanks, err := GetGameLeaderboard(GameKeyCoinCapture, now)
	require.NoError(t, err)
	require.Len(t, coinRanks, 2)
	assert.Equal(t, "High", coinRanks[0].DisplayName)
	assert.Equal(t, "Low", coinRanks[1].DisplayName)

	vaultRanks, err := GetGameLeaderboard(GameKeyVaultDive, now)
	require.NoError(t, err)
	require.Len(t, vaultRanks, 1)
	assert.Equal(t, "Vault", vaultRanks[0].DisplayName)
}

func TestInitializeGameRoundsBackfillsLegacyRows(t *testing.T) {
	truncateTables(t)
	round := GameRound{
		RoundId: "legacy-round", UserId: 201, GameDay: "2026-12-12",
		GameKey: GameKeyCoinCapture, DisplayName: "Legacy", Status: GameSettled,
	}
	require.NoError(t, DB.Create(&round).Error)
	require.NoError(t, DB.Model(&GameRound{}).
		Where("round_id = ?", round.RoundId).
		Update("game_key", "").Error)

	require.NoError(t, InitializeGameRounds())
	var migrated GameRound
	require.NoError(t, DB.Where("round_id = ?", round.RoundId).First(&migrated).Error)
	assert.Equal(t, GameKeyCoinCapture, migrated.GameKey)
}

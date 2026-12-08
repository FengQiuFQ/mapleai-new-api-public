package model

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestTokenFieldPatchDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenAdmissionFixture(t, dialect)
			require.NoError(t, db.AutoMigrate(&TeamToken{}, &Log{}))
			oldLog := LOG_DB
			LOG_DB = db
			t.Cleanup(func() { LOG_DB = oldLog; require.NoError(t, db.Migrator().DropTable(&TeamToken{}, &Log{})) })
			token := Token{UserId: 7, SubsiteID: 2, Name: "unchanged", Key: fmt.Sprintf("patch-%d", time.Now().UnixNano()), Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 100, UsedQuota: 9, UnlimitedQuota: true, Group: "auto", AutoGroups: `["b","a"]`, CrossGroupRetry: true, Admission: TokenAdmissionPolicy{RequestsPerMinute: 19, Quota5h: 50, Quota1d: 90, Quota7d: 100}}
			require.NoError(t, db.Create(&token).Error)
			zero, disabled, limited, blank, never := 0, common.TokenStatusDisabled, false, "", int64(-1)
			zero64 := int64(0)
			result, err := PatchPersonalToken(context.Background(), token.Id, 7, 2, TokenFieldPatch{Status: &disabled, RemainQuota: &zero, UnlimitedQuota: &limited, ExpiredTime: &never, AllowIPs: &blank, Quota5h: &zero64})
			require.NoError(t, err)
			require.Equal(t, 0, result.RemainQuota)
			require.False(t, result.UnlimitedQuota)
			require.Equal(t, int64(0), result.Admission.Quota5h)
			require.Equal(t, int64(90), result.Admission.Quota1d)
			require.Equal(t, 19, result.Admission.RequestsPerMinute)
			require.Equal(t, 9, result.UsedQuota)
			require.Equal(t, "unchanged", result.Name)
			require.JSONEq(t, `["b","a"]`, result.AutoGroups)
			direct := "direct"
			_, err = PatchPersonalToken(context.Background(), token.Id, 7, 3, TokenFieldPatch{Group: &direct})
			require.Error(t, err)
			_, err = PatchPersonalToken(context.Background(), token.Id, 8, 2, TokenFieldPatch{Group: &direct})
			require.Error(t, err)
			var wg sync.WaitGroup
			failures := make(chan error, 2)
			wg.Go(func() {
				_, e := PatchPersonalToken(context.Background(), token.Id, 7, 2, TokenFieldPatch{Group: &direct})
				failures <- e
			})
			wg.Go(func() {
				failures <- db.Model(&Token{}).Where("id = ?", token.Id).UpdateColumn("remain_quota", 500).Error
			})
			wg.Wait()
			close(failures)
			for e := range failures {
				require.NoError(t, e)
			}
			require.NoError(t, db.First(&token, token.Id).Error)
			require.Equal(t, 500, token.RemainQuota)
			require.Empty(t, token.AutoGroups)
			require.False(t, token.CrossGroupRetry)
			require.Equal(t, "unchanged", token.Name)
			for _, revoked := range []bool{false, true} {
				require.NoError(t, db.Create(&TeamToken{TokenID: token.Id, TeamID: 9, UserID: 7, Revoked: revoked}).Error)
				_, err = PatchPersonalToken(context.Background(), token.Id, 7, 2, TokenFieldPatch{RemainQuota: &zero})
				require.ErrorIs(t, err, ErrTeamForbidden)
				require.NoError(t, db.Where("token_id = ?", token.Id).Delete(&TeamToken{}).Error)
			}
			require.NoError(t, db.Model(&Token{}).Where("id = ?", token.Id).Update("team_id", 9).Error)
			_, err = PatchPersonalToken(context.Background(), token.Id, 7, 2, TokenFieldPatch{RemainQuota: &zero})
			require.ErrorIs(t, err, ErrTeamForbidden)
			require.NoError(t, db.Model(&Token{}).Where("id = ?", token.Id).Update("team_id", 0).Error)
			at := int64(1800000000)
			for _, row := range []Log{
				{UserId: 7, SubsiteID: 2, TokenId: token.Id, Type: LogTypeConsume, CreatedAt: at - 86400, Quota: 1000},
				{UserId: 7, SubsiteID: 2, TokenId: token.Id, Type: LogTypeConsume, CreatedAt: at - 86399, Quota: 2},
				{UserId: 7, SubsiteID: 2, TokenId: token.Id, Type: LogTypeConsume, CreatedAt: at, Quota: 3},
				{UserId: 7, SubsiteID: 2, TokenId: token.Id, Type: LogTypeConsume, CreatedAt: at + 1, Quota: 1000},
				{UserId: 7, SubsiteID: 3, TokenId: token.Id, Type: LogTypeConsume, CreatedAt: at, Quota: 1000},
				{UserId: 8, SubsiteID: 2, TokenId: token.Id, Type: LogTypeConsume, CreatedAt: at, Quota: 1000},
				{UserId: 7, SubsiteID: 2, TokenId: token.Id, Type: LogTypeError, CreatedAt: at, Quota: 1000},
			} {
				require.NoError(t, db.Create(&row).Error)
			}
			usage, err := GetPersonalTokenUsage24h(context.Background(), 7, 2, at)
			require.NoError(t, err)
			require.Equal(t, []TokenUsage24h{{TokenID: token.Id, Quota: 5}}, usage)
			require.NoError(t, db.Create(&TeamToken{TokenID: token.Id, TeamID: 9, UserID: 7, Revoked: true}).Error)
			usage, err = GetPersonalTokenUsage24h(context.Background(), 7, 2, at)
			require.NoError(t, err)
			require.Empty(t, usage)
		})
	}
}

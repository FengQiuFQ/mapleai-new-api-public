package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type legacySubsiteFundingChannel struct {
	Id        int `gorm:"primaryKey"`
	SubsiteID int `gorm:"not null;default:0"`
	Type      int
	Key       string `gorm:"not null"`
	Name      string
}

func (legacySubsiteFundingChannel) TableName() string { return "channels" }

func TestSubsiteChannelFundingMigrationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, baseline := range []string{"fresh", "legacy"} {
				t.Run(baseline, func(t *testing.T) {
					db := subsiteIdentityDatabase(t, dialect)
					if baseline == "legacy" {
						require.NoError(t, db.AutoMigrate(&legacySubsiteFundingChannel{}))
						for _, siteID := range []int{0, 9} {
							require.NoError(t, db.Create(&legacySubsiteFundingChannel{SubsiteID: siteID, Type: 1, Key: "retained-fixture-key", Name: "Legacy connection"}).Error)
						}
					}
					for range 2 {
						require.NoError(t, db.AutoMigrate(&Channel{}))
					}
					var rows []Channel
					require.NoError(t, db.Order("id").Find(&rows).Error)
					if baseline == "legacy" {
						require.Len(t, rows, 2)
						for _, row := range rows {
							assert.Equal(t, "retained-fixture-key", row.Key)
							assert.Equal(t, "Legacy connection", row.Name)
							assert.Equal(t, SubsiteFundingModeBalanceOnly, row.SubsiteFundingMode)
						}
						assert.Zero(t, rows[0].SubsiteID)
						assert.Equal(t, 9, rows[1].SubsiteID)
					}
					row := Channel{Name: "Bonus connection", Key: "new-fixture-key", Type: 1, SubsiteID: 9, SubsiteFundingMode: SubsiteFundingModeBonusOnly}
					require.NoError(t, db.Create(&row).Error)
					var loaded Channel
					require.NoError(t, db.First(&loaded, row.Id).Error)
					assert.Equal(t, SubsiteFundingModeBonusOnly, loaded.GetFundingMode())
				})
			}
		})
	}
}

func TestSubsiteChannelFundingModeLegacyDefaultAndInvalidFailClosed(t *testing.T) {
	legacy := Channel{}
	assert.Equal(t, SubsiteFundingModeBalanceOnly, legacy.GetFundingMode())
	require.NoError(t, normalizeSubsiteChannelFundingMode(&legacy))
	assert.Equal(t, SubsiteFundingModeBalanceOnly, legacy.SubsiteFundingMode)
	invalid := Channel{SubsiteFundingMode: "unknown-wallet"}
	assert.Equal(t, "unknown-wallet", invalid.GetFundingMode())
	assert.ErrorIs(t, normalizeSubsiteChannelFundingMode(&invalid), ErrSubsiteInvalid)
	assert.Equal(t, "unknown-wallet", invalid.SubsiteFundingMode)
}

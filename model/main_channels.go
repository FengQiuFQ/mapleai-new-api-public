package model

import "gorm.io/gorm"

// MainChannelScope is the administrative main-site boundary. Relay/cache
// lookups deliberately retain their separate, tenant-authorized lookup path.
func MainChannelScope(query *gorm.DB) *gorm.DB {
	return query.Where("subsite_id = ?", 0)
}

func GetMainChannelByID(id int, selectAll bool) (*Channel, error) {
	channel := &Channel{}
	query := DB.Scopes(MainChannelScope)
	if !selectAll {
		query = query.Omit("key")
	}
	if err := query.First(channel, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return channel, nil
}

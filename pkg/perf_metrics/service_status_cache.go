package perfmetrics

import (
	"math"
	"sort"
)

type cacheTokens struct{ read, total int64 }
type cacheStats struct {
	read, total, filteredRead, filteredTotal int64
	users, excluded                          int
}

// Same conservative gates as reference #756: at least four active users, a
// healthy Q3, and both -35pp from Q3 and -15pp from the median. At most 40% of
// users are removed, so a genuine channel-wide cache drop remains visible.
func filterCacheOutliers(users map[int]cacheTokens) cacheStats {
	type observation struct {
		id int
		cacheTokens
		rate float64
	}
	observations := make([]observation, 0, len(users))
	stats := cacheStats{}
	for id, value := range users {
		if value.total <= 0 {
			continue
		}
		value.read = min(max(value.read, 0), value.total)
		observations = append(observations, observation{id: id, cacheTokens: value, rate: float64(value.read) / float64(value.total)})
		stats.read += value.read
		stats.total += value.total
	}
	stats.users = len(observations)
	sort.Slice(observations, func(i, j int) bool {
		if observations[i].rate != observations[j].rate {
			return observations[i].rate < observations[j].rate
		}
		if observations[i].total != observations[j].total {
			return observations[i].total > observations[j].total
		}
		return observations[i].id < observations[j].id
	})
	quantile := func(fraction float64) float64 {
		position := float64(len(observations)-1) * fraction
		low := int(math.Floor(position))
		high := int(math.Ceil(position))
		return observations[low].rate + (observations[high].rate-observations[low].rate)*(position-float64(low))
	}
	var median, q3 float64
	if len(observations) >= 4 {
		median, q3 = quantile(.5), quantile(.75)
	}
	cap := max(1, int(math.Floor(float64(len(observations))*.4)))
	for index, user := range observations {
		if len(observations) >= 4 && q3 >= .5 && user.rate < q3-.35 && user.rate < median-.15 && index < cap {
			stats.excluded++
			continue
		}
		stats.filteredRead += user.read
		stats.filteredTotal += user.total
	}
	return stats
}

func applyCacheStats(stats *ServiceStatusStats, value cacheStats) {
	stats.CacheReadTokens = value.read
	stats.CacheTotalTokens = value.total
	stats.CacheFilteredReadTokens = value.filteredRead
	stats.CacheFilteredTotalTokens = value.filteredTotal
	stats.CacheUserCount = value.users
	stats.CacheExcludedUserCount = value.excluded
	if value.filteredTotal > 0 {
		rate := float64(value.filteredRead) / float64(value.filteredTotal)
		stats.CacheRate = &rate
	}
}

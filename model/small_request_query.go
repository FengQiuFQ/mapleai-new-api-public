package model

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func (store *SmallRequestStore) filteredOccurrences(ctx context.Context, filter requestcapture.SmallFilter, cutoff time.Time) *gorm.DB {
	records := store.DB.WithContext(ctx).Model(&SmallRequestRecord{}).Select("id")
	if filter.UserID > 0 {
		records = records.Where("user_id = ?", filter.UserID)
	}
	if filter.APIKeyID > 0 {
		records = records.Where("api_key_id = ?", filter.APIKeyID)
	}
	if filter.Model != "" {
		records = records.Where("model = ?", filter.Model)
	}
	query := store.DB.WithContext(ctx).Model(&SmallRequestOccurrence{}).Where("record_id IN (?) AND seen_at > ?", records, cutoff.UnixNano())
	if !filter.From.IsZero() {
		query = query.Where("seen_at >= ?", filter.From.UnixNano())
	}
	if !filter.To.IsZero() {
		query = query.Where("seen_at <= ?", filter.To.UnixNano())
	}
	if filter.RequestID != "" {
		query = query.Where("request_id = ?", filter.RequestID)
	}
	if filter.Status > 0 {
		query = query.Where("status = ?", filter.Status)
	}
	return query
}

// Summaries stream occurrence metadata instead of loading body blobs or storing
// growing JSON histories. Exact cutoff filtering prevents a partial hour from
// claiming older usage or first-sample identity as current evidence.
func (store *SmallRequestStore) summarize(ctx context.Context, row SmallRequestRecord, query *gorm.DB, cutoff time.Time) (requestcapture.SmallRecord, error) {
	out := requestcapture.SmallRecord{ID: row.ID, Bucket: time.Unix(0, row.Bucket), UserID: row.UserID, APIKeyID: row.APIKeyID, Model: row.Model, RequestIDs: []string{}}
	if err := common.Unmarshal([]byte(row.Data), &out.Data); err != nil {
		return out, err
	}
	if row.FirstSeen <= cutoff.UnixNano() {
		out.Data.FirstUsage = nil
		out.Data.RequestVolatileHeaders = nil
		out.Data.GroupID = 0
	}
	rows, err := query.WithContext(ctx).Where("record_id = ?", row.ID).Order("seen_at,id").Rows()
	if err != nil {
		return out, err
	}
	defer rows.Close()
	cost := decimal.Zero
	for rows.Next() {
		var occurrence SmallRequestOccurrence
		if err := store.DB.ScanRows(rows, &occurrence); err != nil {
			return out, err
		}
		if out.RepeatCount == 0 {
			out.FirstSeen = time.Unix(0, occurrence.SeenAt)
		}
		out.RepeatCount++
		out.LastSeen = time.Unix(0, occurrence.SeenAt)
		out.Status = occurrence.Status
		out.InputTokens += int64(occurrence.InputTokens)
		out.OutputTokens += int64(occurrence.OutputTokens)
		out.CacheReadTokens += int64(occurrence.CacheReadTokens)
		out.CacheCreationTokens += int64(occurrence.CacheCreationTokens)
		out.RawBytes += occurrence.RawBytes
		amount, err := decimal.NewFromString(occurrence.ActualCost)
		if err != nil {
			return out, errors.New("stored small request cost is invalid")
		}
		cost = cost.Add(amount)
		if len(out.RequestIDs) == requestcapture.SmallRecentRequestIDs {
			out.RequestIDs = out.RequestIDs[1:]
		}
		out.RequestIDs = append(out.RequestIDs, occurrence.RequestID)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.ActualCost = cost.String()
	out.ExpiresAt = out.LastSeen.Add(24 * time.Hour)
	return out, nil
}
func (store *SmallRequestStore) List(ctx context.Context, filter requestcapture.SmallFilter) ([]requestcapture.SmallRecord, error) {
	return store.listAt(ctx, filter, time.Now().Add(-24*time.Hour))
}
func (store *SmallRequestStore) listAt(ctx context.Context, filter requestcapture.SmallFilter, cutoff time.Time) ([]requestcapture.SmallRecord, error) {
	type recordID struct {
		RecordID int64
		Latest   int64
	}
	var ids []recordID
	query := store.filteredOccurrences(ctx, filter, cutoff)
	grouped := query.Select("record_id,MAX(seen_at) AS latest").Group("record_id")
	if filter.MinRepeats > 0 {
		grouped = grouped.Having("COUNT(*) >= ?", filter.MinRepeats)
	}
	if err := grouped.Order("latest DESC,record_id DESC").Offset(max(filter.Offset, 0)).Limit(min(max(filter.Limit, 1), 100)).Scan(&ids).Error; err != nil {
		return nil, err
	}
	out := make([]requestcapture.SmallRecord, 0, len(ids))
	for _, id := range ids {
		var row SmallRequestRecord
		if err := store.DB.WithContext(ctx).First(&row, id.RecordID).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		// Listing conditions select groups, but totals show the whole active group.
		summary, err := store.summarize(ctx, row, store.DB.Model(&SmallRequestOccurrence{}).Where("seen_at > ?", cutoff.UnixNano()), cutoff)
		if err != nil {
			return nil, err
		}
		if summary.RepeatCount > 0 {
			out = append(out, summary)
		}
	}
	return out, nil
}
func (store *SmallRequestStore) readBlob(ctx context.Context, row SmallRequestRecord, hash string) ([]byte, error) {
	var blob SmallRequestBlob
	if err := store.DB.WithContext(ctx).Where("bucket = ? AND user_id = ? AND hash = ?", row.Bucket, row.UserID, hash).First(&blob).Error; err != nil {
		return nil, err
	}
	return requestcapture.DecodeSmallBlob(blob.Codec, blob.Payload)
}
func (store *SmallRequestStore) Detail(ctx context.Context, id int64) (*requestcapture.SmallDetail, error) {
	return store.detailAt(ctx, id, time.Now().Add(-24*time.Hour))
}
func (store *SmallRequestStore) detailAt(ctx context.Context, id int64, cutoff time.Time) (*requestcapture.SmallDetail, error) {
	var row SmallRequestRecord
	if err := store.DB.WithContext(ctx).First(&row, id).Error; err != nil {
		return nil, err
	}
	query := store.DB.Model(&SmallRequestOccurrence{}).Where("seen_at > ?", cutoff.UnixNano())
	summary, err := store.summarize(ctx, row, query, cutoff)
	if err != nil {
		return nil, err
	}
	if summary.RepeatCount == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	headers, err := store.readBlob(ctx, row, row.RequestHeaderHash)
	if err != nil {
		return nil, err
	}
	body, err := store.readBlob(ctx, row, row.RequestBodyHash)
	if err != nil {
		return nil, err
	}
	detail := &requestcapture.SmallDetail{Record: summary, RequestBody: string(body), Responses: []requestcapture.SmallResponse{}}
	if err := common.Unmarshal(headers, &detail.RequestHeaders); err != nil {
		return nil, err
	}
	for name, values := range summary.Data.RequestVolatileHeaders {
		detail.RequestHeaders[name] = values
	}
	var samples []SmallRequestResponse
	if err := store.DB.WithContext(ctx).Where("record_id = ?", id).Order("first_seen,id").Find(&samples).Error; err != nil {
		return nil, err
	}
	var withSample int64
	for _, sample := range samples {
		var observed struct {
			Count int64
			First int64
			Last  int64
		}
		if err := store.DB.WithContext(ctx).Model(&SmallRequestOccurrence{}).Select("COUNT(*) AS count,COALESCE(MIN(seen_at),0) AS first,COALESCE(MAX(seen_at),0) AS last").Where("record_id = ? AND response_fingerprint = ? AND seen_at > ?", id, sample.Fingerprint, cutoff.UnixNano()).Scan(&observed).Error; err != nil {
			return nil, err
		}
		if observed.Count == 0 {
			continue
		}
		withSample += observed.Count
		response := requestcapture.SmallResponse{Fingerprint: sample.Fingerprint, FirstSeen: time.Unix(0, observed.First), LastSeen: time.Unix(0, observed.Last), RepeatCount: observed.Count}
		if err := common.Unmarshal([]byte(sample.Data), &response.Data); err != nil {
			return nil, err
		}
		if sample.FirstSeen <= cutoff.UnixNano() {
			response.Data.Usage = nil
			response.Data.VolatileHeaders = nil
		}
		headers, err := store.readBlob(ctx, row, sample.HeaderHash)
		if err != nil {
			return nil, err
		}
		if err := common.Unmarshal(headers, &response.Headers); err != nil {
			return nil, err
		}
		for name, values := range response.Data.VolatileHeaders {
			response.Headers[name] = values
		}
		body, err := store.readBlob(ctx, row, sample.BodyHash)
		if err != nil {
			return nil, err
		}
		response.Body = string(body)
		detail.Responses = append(detail.Responses, response)
	}
	detail.Record.OmittedResponses = detail.Record.RepeatCount - withSample
	detail.Curl = requestcapture.SmallCurl(summary.Data.Method, summary.Data.Path, detail.RequestHeaders, body)
	return detail, nil
}
func (store *SmallRequestStore) Stats(ctx context.Context) (requestcapture.SmallStats, error) {
	cutoff := time.Now().Add(-24 * time.Hour)
	out := requestcapture.SmallStats{StoredLimitBytes: requestcapture.SmallStoredBytesLimit, RepeatDistribution: map[string]int64{}, Skipped: map[string]int64{}, Ready: store.Ready(ctx)}
	var total struct {
		Requests int64
		Records  int64
		RawBytes int64
		Oldest   int64
		Newest   int64
	}
	if err := store.DB.WithContext(ctx).Model(&SmallRequestOccurrence{}).Select("COUNT(*) AS requests,COUNT(DISTINCT record_id) AS records,COALESCE(SUM(raw_bytes),0) AS raw_bytes,COALESCE(MIN(seen_at),0) AS oldest,COALESCE(MAX(seen_at),0) AS newest").Where("seen_at > ?", cutoff.UnixNano()).Scan(&total).Error; err != nil {
		return out, err
	}
	out.Requests, out.Records, out.RawBytes = total.Requests, total.Records, total.RawBytes
	out.Duplicates = out.Requests - out.Records
	if total.Requests > 0 {
		oldest, newest := time.Unix(0, total.Oldest), time.Unix(0, total.Newest)
		out.Oldest, out.Newest = &oldest, &newest
	}
	size, err := store.StoredBytes(ctx)
	if err != nil {
		return out, err
	}
	out.StoredBytes = size
	out.QuotaFull = size >= out.StoredLimitBytes
	out.SavedBytes = max(out.RawBytes-size, 0)
	var distribution []struct {
		Repeats    int64
		GroupCount int64
	}
	sub := store.DB.Model(&SmallRequestOccurrence{}).Select("record_id,COUNT(*) AS repeats").Where("seen_at > ?", cutoff.UnixNano()).Group("record_id")
	if err := store.DB.WithContext(ctx).Table("(?) AS repetitions", sub).Select("repeats,COUNT(*) AS group_count").Group("repeats").Scan(&distribution).Error; err != nil {
		return out, err
	}
	for _, bucket := range distribution {
		key := "1"
		if bucket.Repeats >= 10 {
			key = "10+"
		} else if bucket.Repeats >= 2 {
			key = "2-9"
		}
		out.RepeatDistribution[key] += bucket.GroupCount
	}
	var skipped []SmallRequestSkip
	if err := store.DB.WithContext(ctx).Where("bucket >= ?", cutoff.Truncate(time.Hour).UnixNano()).Find(&skipped).Error; err != nil {
		return out, err
	}
	for _, row := range skipped {
		out.Skipped[row.Reason] += row.Count
	}
	return out, nil
}

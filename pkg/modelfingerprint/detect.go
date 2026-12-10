package modelfingerprint

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ReferenceVersion = "5322846049ec9c41f93c42f069223a2b73a85281"

var (
	defaultBank           = sync.OnceValues(LoadBank)
	ErrPermanentRequest   = errors.New("fingerprint request rejected")
	ErrIncompleteResponse = errors.New("fingerprint response incomplete")
	ErrRateLimited        = errors.New("fingerprint rate limited")
	gptVersionPattern     = regexp.MustCompile(`^gpt-([0-9]+)(?:\.([0-9]+))?(-[a-z0-9-]+)?$`)
)

// Detection contains only bounded attribution metadata. Prompt text, replies,
// provider configuration and transport errors are never part of the result.
type Detection struct {
	Status, Reason, Method string
	CandidateModel         string
	Confidence             *float64
	LowConfidence          bool
	UsedSamples, Requests  int
	BehaviorModel          string
	BehaviorSimilarity     *float64
}

// ModelMeetsRequest accepts an exact match or a newer GPT version in the same
// series. Sol, Astra and other suffixes are distinct series, not ordered tiers.
func ModelMeetsRequest(requested, identified string) bool {
	requested = normNumericModelID(strings.ToLower(requested))
	identified = normNumericModelID(strings.ToLower(identified))
	if requested == "" || identified == "" {
		return false
	}
	if requested == identified {
		return true
	}
	expected := gptVersionPattern.FindStringSubmatch(requested)
	actual := gptVersionPattern.FindStringSubmatch(identified)
	if expected == nil || actual == nil || expected[3] != actual[3] {
		return false
	}
	var versions [2][2]uint64
	for i, parts := range [][]string{expected, actual} {
		for j := range 2 {
			if parts[j+1] == "" {
				continue
			}
			value, err := strconv.ParseUint(parts[j+1], 10, 64)
			if err != nil {
				return false
			}
			versions[i][j] = value
		}
	}
	return versions[1][0] > versions[0][0] || (versions[1][0] == versions[0][0] && versions[1][1] >= versions[0][1])
}

// Detect uses the reference fingerprint calibration with bounded serial probes.
// Stop at the first valid sample, retry zero samples at most three times, and
// recheck a mismatch twice. Matching or newer results above 60% are adopted. Counts
// include every actual sample/request; confidence belongs to the chosen check.
func Detect(ctx context.Context, caller BehavioralCaller, requestedModel string) (Detection, error) {
	bank, err := defaultBank()
	if err != nil {
		return Detection{Status: "inconclusive", Reason: "reference_unavailable"}, err
	}
	var seed [8]byte
	if _, err := cryptorand.Read(seed[:]); err != nil {
		return Detection{Status: "inconclusive", Reason: "challenge_unavailable"}, err
	}
	return detect(ctx, caller, requestedModel, bank, rand.New(rand.NewSource(int64(binary.LittleEndian.Uint64(seed[:])))))
}

func detect(ctx context.Context, caller BehavioralCaller, requestedModel string, bank *Bank, random *rand.Rand) (Detection, error) {
	result := Detection{Status: "inconclusive", Reason: "insufficient_samples", Method: "numeric", LowConfidence: true}
	if ctx.Err() != nil {
		result.Reason = "probe_timeout"
		return result, ctx.Err()
	}
	family, _ := FamilyForModel(requestedModel)
	if expected := bank.NumericModel(requestedModel); expected != nil {
		family = expected.Family
	}
	hasNumericFamily := false
	for _, candidate := range bank.Numeric.Models {
		if candidate.Family == family {
			hasNumericFamily = true
			break
		}
	}
	if !hasNumericFamily {
		result.Method, result.Reason = "behavioral", "model_reference_unavailable"
		behavior, err := CompareBehavior(ctx, caller, requestedModel, bank, Attribution{Family: family, LowConfidence: true})
		result.Requests = len(BehaviorProbes)
		if err != nil {
			return result, err
		}
		if len(behavior.Top3) > 0 {
			top := behavior.Top3[0]
			result.CandidateModel, result.Confidence, result.UsedSamples = top.ModelID, &top.Similarity, len(BehaviorProbes)
			result.LowConfidence = top.Similarity < .90 || (len(behavior.Top3) > 1 && top.Similarity-behavior.Top3[1].Similarity < .05)
		}
		return result, nil
	}
	challenges := GenerateChallenges(12, random)
	expectedID := requestedModel
	maxTokens := 4096
	if expected := bank.NumericModel(requestedModel); expected != nil {
		expectedID = expected.ID
		if expected.ReferenceSamples > 0 {
			maxTokens = 16384
		}
	}
	if family == "deepseek" {
		maxTokens = 16384
	}
	failureReason := "invalid_sample"
	for range 3 {
		var attribution Attribution
		for retry := range 4 {
			if ctx.Err() != nil {
				break
			}
			challenge := challenges[result.Requests]
			answer, err := caller.Call(ctx, requestedModel, challenge.Prompt, maxTokens)
			result.Requests++
			failureReason = "invalid_sample"
			if err != nil {
				failureReason = "request_failed"
				switch {
				case errors.Is(err, ErrPermanentRequest):
					failureReason = "request_rejected"
				case errors.Is(err, ErrRateLimited):
					failureReason = "rate_limited"
				case errors.Is(err, ErrIncompleteResponse):
					failureReason = "incomplete_response"
				}
			} else {
				attribution = Attribute([]Output{{Text: answer, ExpectedCount: challenge.ExpectedCount}}, bank)
				if attribution.UsedOutputs > 0 {
					result.UsedSamples++
					break
				}
			}
			if retry < 3 {
				timer := time.NewTimer(time.Duration(retry+1) * 100 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-timer.C:
				}
			}
		}
		if attribution.UsedOutputs == 0 {
			if result.Status == "degraded" {
				if ctx.Err() != nil {
					return result, nil
				}
				continue
			}
			result.Reason = failureReason
			if ctx.Err() != nil {
				result.Reason = "probe_timeout"
			}
			return result, ctx.Err()
		}
		matches := attribution.TopProb > .60 && ModelMeetsRequest(expectedID, attribution.TopModel)
		if matches || result.Status != "degraded" {
			result.CandidateModel, result.Confidence = attribution.TopModel, &attribution.TopProb
			result.LowConfidence = attribution.TopProb <= .60
			if result.LowConfidence {
				result.Reason = "low_confidence"
				return result, nil
			}
			if matches {
				result.Reason = ""
				if result.Status == "degraded" {
					result.Reason = "matched_on_recheck"
				}
				result.Status = "healthy"
				return result, nil
			}
			result.Status, result.Reason = "degraded", "model_mismatch"
		}
	}
	return result, nil
}

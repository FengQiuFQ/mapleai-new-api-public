package modelfingerprint

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
)

const ReferenceVersion = "6913114843149bbb7fee88e487f3a8dbd933fd17"

var (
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

// IdentificationModelLabel preserves the reference bank's combined class when
// older observations contain only its canonical model ID.
func IdentificationModelLabel(name string) string {
	if normNumericModelID(strings.ToLower(name)) == "gpt-6-astra" {
		return "gpt-6-astra/6.1-sol"
	}
	return name
}

// ModelMeetsRequest accepts an exact match or a newer GPT version in the same
// series. Sol, Astra and other suffixes are distinct series, not ordered tiers.
func ModelMeetsRequest(requested, identified string) bool {
	requested = normNumericModelID(strings.ToLower(requested))
	identified = normNumericModelID(strings.ToLower(IdentificationModelLabel(identified)))
	if requested == "" || identified == "" {
		return false
	}
	if requested == identified {
		return true
	}
	// The reference detector deliberately combines these aliases into one
	// fingerprint class; do not invent an exact identity within that class.
	if identified == "gpt-6-astra/6.1-sol" {
		return requested == "gpt-6-astra" || requested == "gpt-6.1-sol"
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

// Detect uses the pinned reference SDK for challenge generation and scoring.
// One valid response yields a candidate ranking, not a calibrated probability.
// Keep the first valid sample, retry empty checks three times and mismatches twice.
func Detect(ctx context.Context, caller BehavioralCaller, requestedModel string) (Detection, error) {
	detector, err := currentDetector()
	if err != nil {
		return Detection{Status: "inconclusive", Reason: "reference_unavailable"}, err
	}
	return detect(ctx, caller, requestedModel, detector)
}

func detect(ctx context.Context, caller BehavioralCaller, requestedModel string, detector *lmfpd.Detector) (Detection, error) {
	result := Detection{Status: "inconclusive", Reason: "insufficient_samples", Method: "numeric", LowConfidence: true}
	if ctx.Err() != nil {
		result.Reason = "probe_timeout"
		return result, ctx.Err()
	}
	failureReason := "invalid_sample"
	bestScore := -1e300
	for range 3 {
		var analysis *lmfpd.Analysis
		for retry := range 4 {
			if ctx.Err() != nil {
				break
			}
			challenges, err := lmfpd.GenerateChallenges(1)
			if err != nil {
				return result, err
			}
			challenge := challenges[0]
			// The reference OpenAI requests omit output token caps. The caller
			// keeps the existing transport, credential and model mapping path.
			answer, err := caller.Call(ctx, requestedModel, challenge.Prompt, 0)
			result.Requests++
			failureReason = "invalid_sample"
			if err != nil {
				failureReason = "request_failed"
				switch {
				case errors.Is(err, ErrPermanentRequest):
					failureReason = "request_rejected"
					if result.CandidateModel == "" {
						result.Reason = failureReason
					}
					return result, nil
				case errors.Is(err, ErrRateLimited):
					failureReason = "rate_limited"
				case errors.Is(err, ErrIncompleteResponse):
					failureReason = "incomplete_response"
				}
			} else {
				analysis, err = detector.Analyze([]lmfpd.Output{{Text: answer, ExpectedCount: challenge.ExpectedCount}}, false)
				if err != nil {
					return result, err
				}
				if analysis.UsedOutputs > 0 && len(analysis.Results) > 0 {
					result.UsedSamples++
					break
				}
				analysis = nil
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
		if analysis == nil {
			if result.CandidateModel != "" {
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
		candidate := analysis.Results[0]
		matches := ModelMeetsRequest(requestedModel, candidate.DisplayName)
		if matches || candidate.Score > bestScore {
			result.CandidateModel, result.Confidence = candidate.DisplayName, analysis.Probability
			result.LowConfidence = analysis.Probability == nil || *analysis.Probability <= .60
			result.Status, result.Reason = "inconclusive", "partial_ranking"
			bestScore = candidate.Score
		}
		if matches {
			return result, nil
		}
	}
	return result, nil
}

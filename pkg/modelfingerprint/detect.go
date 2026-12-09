package modelfingerprint

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"math/rand"
	"sync"
)

const ReferenceVersion = "5322846049ec9c41f93c42f069223a2b73a85281"

var (
	defaultBank           = sync.OnceValues(LoadBank)
	ErrPermanentRequest   = errors.New("fingerprint request rejected")
	ErrIncompleteResponse = errors.New("fingerprint response incomplete")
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

// Detect follows the reference's three-sample batches, 90% early stop, and
// ten-request limit. Behavioral results supplement low-confidence attribution;
// they never turn its similarity into a numeric attribution probability.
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
	challenges := GenerateChallenges(10, random)
	outputs := make([]Output, 0, 10)
	var attribution Attribution
	for result.Requests < len(challenges) && ctx.Err() == nil {
		batch := min(3, len(challenges)-result.Requests)
		type sample struct {
			output Output
			err    error
		}
		samples := make([]sample, batch)
		var workers sync.WaitGroup
		for i := range batch {
			challenge := challenges[result.Requests+i]
			workers.Go(func() {
				maxTokens := 4096
				if ref := bank.NumericModel(requestedModel); (ref != nil && ref.ReferenceSamples > 0) || family == "deepseek" {
					maxTokens = 16384
				}
				answer, err := caller.Call(ctx, requestedModel, challenge.Prompt, maxTokens)
				samples[i] = sample{output: Output{Text: answer, ExpectedCount: challenge.ExpectedCount}, err: err}
			})
		}
		workers.Wait()
		result.Requests += batch
		failures, permanent := 0, false
		for _, sample := range samples {
			if sample.err != nil {
				failures++
				permanent = permanent || errors.Is(sample.err, ErrPermanentRequest)
				continue
			}
			if Usable(sample.output.Text, sample.output.ExpectedCount, bank.Numeric.MinimumValidNumbers) {
				outputs = append(outputs, sample.output)
			}
		}
		attribution = Attribute(outputs, bank)
		if permanent || failures == batch || (attribution.UsedOutputs >= 3 && attribution.TopProb >= .90) {
			break
		}
	}
	result.UsedSamples = attribution.UsedOutputs
	if ctx.Err() != nil {
		result.Reason = "probe_timeout"
		return result, ctx.Err()
	}
	if attribution.UsedOutputs < 3 {
		return result, nil
	}
	result.CandidateModel, result.Confidence = attribution.TopModel, &attribution.TopProb
	result.LowConfidence = attribution.LowConfidence
	if attribution.LowConfidence {
		result.Reason = "low_confidence"
		behavior, err := CompareBehavior(ctx, caller, requestedModel, bank, attribution)
		result.Requests += len(BehaviorProbes)
		if err == nil && len(behavior.Top3) > 0 {
			result.BehaviorModel, result.BehaviorSimilarity = behavior.Top3[0].ModelID, &behavior.Top3[0].Similarity
		}
		return result, nil
	}
	expected := bank.NumericModel(requestedModel)
	if expected == nil {
		result.Reason = "model_reference_unavailable"
		return result, nil
	}
	if attribution.TopModel == expected.ID {
		result.Status, result.Reason = "healthy", ""
	} else {
		result.Status, result.Reason = "degraded", "model_mismatch"
	}
	return result, nil
}

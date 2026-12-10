package modelfingerprint

import (
	"context"
	"errors"
	"math/rand"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type detectionFixture struct {
	answer    string
	answers   []string
	err       error
	failFirst int64
	cancel    context.CancelFunc
	calls     atomic.Int64
}

func (f *detectionFixture) Call(context.Context, string, string, int) (string, error) {
	call := f.calls.Add(1)
	if call <= f.failFirst {
		return "", errors.New("temporary fixture failure")
	}
	if f.cancel != nil {
		f.cancel()
	}
	if call <= int64(len(f.answers)) {
		return f.answers[call-1], f.err
	}
	return f.answer, f.err
}

func TestDetectionCompletedSamplesIdentifyTheCandidateInsteadOfEchoingTheRequestedModel(t *testing.T) {
	bank := bankForTest(t)
	actual := bank.Numeric.Models[0]
	answer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), actual.Counts, 360))
	for _, requested := range []string{actual.ID, bank.Numeric.Models[8].ID, "gpt-unlisted-fixture"} {
		t.Run(requested, func(t *testing.T) {
			caller := &detectionFixture{answer: answer}
			result, err := detect(context.Background(), caller, requested, bank, rand.New(rand.NewSource(7)))
			require.NoError(t, err)
			require.Equal(t, actual.ID, result.CandidateModel)
			require.Positive(t, result.UsedSamples)
			require.LessOrEqual(t, result.Requests, 3)
			require.EqualValues(t, result.Requests, caller.calls.Load())
			require.NotNil(t, result.Confidence)
			if requested == actual.ID {
				require.Equal(t, "healthy", result.Status)
			} else {
				require.Equal(t, "degraded", result.Status)
				require.Equal(t, "model_mismatch", result.Reason)
			}
		})
	}
}

func TestDetectionRetriesZeroSamplesThreeTimesAndStopsAtTheFirstSample(t *testing.T) {
	bank := bankForTest(t)
	actual := bank.Numeric.Models[0]
	answer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), actual.Counts, 360))
	caller := &detectionFixture{answer: answer, failFirst: 3}
	result, err := detect(context.Background(), caller, actual.ID, bank, rand.New(rand.NewSource(7)))
	require.NoError(t, err)
	require.Equal(t, "healthy", result.Status)
	require.Equal(t, 1, result.UsedSamples)
	require.Equal(t, 4, result.Requests)
	require.EqualValues(t, result.Requests, caller.calls.Load())
}

func TestDetectionAdoptsAboveSixtyPercentWithTheActualSampleCount(t *testing.T) {
	bank := bankForTest(t)
	actual := bank.Numeric.Models[0]
	answer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), actual.Counts, 360))
	caller := &detectionFixture{answer: answer, failFirst: 2}
	result, err := detect(context.Background(), caller, actual.ID, bank, rand.New(rand.NewSource(7)))
	require.NoError(t, err)
	require.Equal(t, "healthy", result.Status)
	require.Equal(t, 1, result.UsedSamples)
	require.Equal(t, 3, result.Requests)
	require.Greater(t, *result.Confidence, .60)
}

func TestDetectionAdoptionThresholdIsSixtyPercent(t *testing.T) {
	for _, confidence := range []float64{.5999, .6001} {
		t.Run(itoa(int(confidence*10000)), func(t *testing.T) {
			bank := bankForTest(t)
			actual := bank.Numeric.Models[0]
			answer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), actual.Counts, 360))
			// Set only the calibration temperature. The real scoring and the
			// production detector still process the complete sample responses.
			scores := Attribute([]Output{{Text: answer, ExpectedCount: 360}}, bank).Results
			values := make([]float64, len(scores))
			for i := range scores {
				values[i] = scores[i].Score
			}
			low, high := 0., 100.
			for range 60 {
				mid := (low + high) / 2
				if softmax(mid, values)[0] > confidence {
					high = mid
				} else {
					low = mid
				}
			}
			for key, calibration := range bank.Numeric.Calibration {
				calibration.Beta = (low + high) / 2
				bank.Numeric.Calibration[key] = calibration
			}
			caller := &detectionFixture{answer: answer}
			result, err := detect(context.Background(), caller, actual.ID, bank, rand.New(rand.NewSource(7)))
			require.NoError(t, err)
			require.InDelta(t, confidence, *result.Confidence, .000001)
			if confidence > .60 {
				require.Equal(t, "healthy", result.Status)
				require.Equal(t, 1, result.Requests)
			} else {
				require.Equal(t, "inconclusive", result.Status)
				require.Equal(t, "low_confidence", result.Reason)
				require.Equal(t, 1, result.Requests)
			}
		})
	}
}

func TestDetectionKeepsCompletedAttributionWhenTheBatchDeadlineExpires(t *testing.T) {
	bank := bankForTest(t)
	actual := bank.Numeric.Models[0]
	answer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), actual.Counts, 360))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	caller := &detectionFixture{answer: answer, cancel: cancel}
	result, err := detect(ctx, caller, actual.ID, bank, rand.New(rand.NewSource(7)))
	require.NoError(t, err)
	require.Equal(t, "healthy", result.Status)
	require.Equal(t, 1, result.UsedSamples)
}

func TestDetectionBoundsZeroSampleRetriesAndDoesNotInventASubstitution(t *testing.T) {
	bank := bankForTest(t)
	for _, failure := range []error{ErrPermanentRequest, errors.New("transient fixture failure")} {
		caller := &detectionFixture{err: failure}
		result, err := detect(context.Background(), caller, bank.Numeric.Models[0].ID, bank, rand.New(rand.NewSource(7)))
		require.NoError(t, err)
		expectedCalls := 4
		if errors.Is(failure, ErrPermanentRequest) {
			require.Equal(t, "request_rejected", result.Reason)
		} else {
			require.Equal(t, "request_failed", result.Reason)
		}
		require.EqualValues(t, expectedCalls, caller.calls.Load())
		require.Equal(t, "inconclusive", result.Status)
		require.Empty(t, result.CandidateModel)
		require.Nil(t, result.Confidence)
	}
}

func TestDetectionBoundsInvalidSamplesAndDoesNotPublishAnUnfinishedGuess(t *testing.T) {
	bank := bankForTest(t)
	caller := &detectionFixture{answer: "1, 2, 3"}
	result, err := detect(context.Background(), caller, bank.Numeric.Models[0].ID, bank, rand.New(rand.NewSource(7)))
	require.NoError(t, err)
	require.EqualValues(t, 4, caller.calls.Load())
	require.Zero(t, result.UsedSamples)
	require.Equal(t, "inconclusive", result.Status)
	require.Empty(t, result.CandidateModel)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	caller.calls.Store(0)
	_, err = detect(ctx, caller, bank.Numeric.Models[0].ID, bank, rand.New(rand.NewSource(7)))
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, caller.calls.Load())
}

func TestDetectionRechecksMismatchTwiceAndPrefersAMatchingResult(t *testing.T) {
	bank := bankForTest(t)
	wrong, expected := bank.Numeric.Models[0], bank.Numeric.Models[8]
	wrongAnswer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), wrong.Counts, 360))
	rightAnswer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), expected.Counts, 360))
	for _, tc := range []struct {
		name    string
		answers []string
		calls   int
		status  string
	}{
		{"first sample matches", []string{rightAnswer}, 1, "healthy"},
		{"first recheck matches", []string{wrongAnswer, rightAnswer}, 2, "healthy"},
		{"second recheck matches", []string{wrongAnswer, wrongAnswer, rightAnswer}, 3, "healthy"},
		{"all checks mismatch", []string{wrongAnswer, wrongAnswer, wrongAnswer}, 3, "degraded"},
		{"empty recheck then match", []string{wrongAnswer, "", "", "", "", rightAnswer}, 6, "healthy"},
		{"empty rechecks preserve mismatch", []string{wrongAnswer, "", "", "", "", "", "", "", ""}, 9, "degraded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &detectionFixture{answers: tc.answers}
			result, err := detect(context.Background(), caller, expected.ID, bank, rand.New(rand.NewSource(7)))
			require.NoError(t, err)
			require.Equal(t, tc.status, result.Status)
			require.Equal(t, tc.calls, result.Requests)
			require.EqualValues(t, tc.calls, caller.calls.Load())
			if tc.status == "healthy" {
				require.Equal(t, expected.ID, result.CandidateModel)
				if tc.calls > 1 {
					require.Equal(t, "matched_on_recheck", result.Reason)
				}
			} else {
				require.Equal(t, wrong.ID, result.CandidateModel)
			}
		})
	}
}

func TestDetectionAcceptsNewerGPTVersionsWithoutMaskingDowngradesOrSeriesChanges(t *testing.T) {
	bank := bankForTest(t)
	// Reuse calibrated fixture distributions; only the version labels change.
	newer, lower := &bank.Numeric.Models[0], &bank.Numeric.Models[8]
	newer.ID, newer.Family = "gpt-6.2-sol", "gpt"
	lower.ID, lower.Family = "gpt-6-sol", "gpt"
	bank.Numeric.Robust.ModelOrder[0], bank.Numeric.Robust.ModelOrder[8] = newer.ID, lower.ID
	newerAnswer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), newer.Counts, 360))
	lowerAnswer := numbersToProbeText(sampleFromCounts(rand.New(rand.NewSource(42)), lower.Counts, 360))
	for _, tc := range []struct {
		name, requested, status string
		answers                 []string
		calls                   int
	}{
		{"newer version", "gpt-6.1-sol", "healthy", []string{newerAnswer}, 1},
		{"same version", "gpt-6.2-sol", "healthy", []string{newerAnswer}, 1},
		{"prefixed request", "openai/gpt-6.1-sol", "healthy", []string{newerAnswer}, 1},
		{"upgrade on recheck", "gpt-6.1-sol", "healthy", []string{lowerAnswer, newerAnswer}, 2},
		{"lower version", "gpt-6.3-sol", "degraded", []string{newerAnswer, newerAnswer, newerAnswer}, 3},
		{"different series", "gpt-6.1-astra", "degraded", []string{newerAnswer, newerAnswer, newerAnswer}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &detectionFixture{answers: tc.answers}
			result, err := detect(context.Background(), caller, tc.requested, bank, rand.New(rand.NewSource(7)))
			require.NoError(t, err)
			require.Equal(t, tc.status, result.Status)
			require.Equal(t, newer.ID, result.CandidateModel)
			require.Greater(t, *result.Confidence, .60)
			require.Equal(t, tc.calls, result.Requests)
			require.EqualValues(t, tc.calls, caller.calls.Load())
		})
	}
}

func TestModelMeetsRequestComparesVersionsWithinTheSameSeries(t *testing.T) {
	for _, tc := range []struct {
		requested, identified string
		matches               bool
	}{
		{"gpt-6.1-sol", "gpt-6.2-sol", true},
		{"gpt-6.2-astra", "gpt-6.10-astra", true},
		{"gpt-6.2-sol", "gpt-7-sol", true},
		{"gpt-6-sol", "gpt-6.0-sol", true},
		{"gpt-5.6-terra", "gpt-6.1-terra", true},
		{" OPENAI/GPT-6.1-SOL ", "gpt-6.2-sol", true},
		{"gpt-6.2-sol", "gpt-6.1-sol", false},
		{"gpt-6.2-astra", "gpt-6.2-sol", false},
		{"gpt-6.1-sol", "gpt-6.2-astra", false},
		{"gpt-6.1-sol", "claude-sonnet-5", false},
		{"unknown-model", "unknown-model", true},
		{"unknown-model", "unknown-model-v2", false},
		{"gpt-6.1-sol", "gpt-999999999999999999999-sol", false},
		{"", "", false},
	} {
		t.Run(tc.requested+"->"+tc.identified, func(t *testing.T) {
			require.Equal(t, tc.matches, ModelMeetsRequest(tc.requested, tc.identified))
		})
	}
}

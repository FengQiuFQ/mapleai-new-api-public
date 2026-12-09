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
	answer string
	err    error
	calls  atomic.Int64
}

func (f *detectionFixture) Call(context.Context, string, string, int) (string, error) {
	f.calls.Add(1)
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
			require.GreaterOrEqual(t, result.UsedSamples, 3)
			require.LessOrEqual(t, result.Requests, 10)
			require.EqualValues(t, result.Requests, caller.calls.Load())
			require.NotNil(t, result.Confidence)
			if requested == actual.ID {
				require.Equal(t, "healthy", result.Status)
			} else if bank.NumericModel(requested) != nil {
				require.Equal(t, "degraded", result.Status)
			} else {
				require.Equal(t, "inconclusive", result.Status)
				require.Equal(t, "model_reference_unavailable", result.Reason)
			}
		})
	}
}

func TestDetectionStopsRejectedRequestsAndDoesNotInventASubstitution(t *testing.T) {
	bank := bankForTest(t)
	for _, failure := range []error{ErrPermanentRequest, errors.New("transient fixture failure")} {
		caller := &detectionFixture{err: failure}
		result, err := detect(context.Background(), caller, bank.Numeric.Models[0].ID, bank, rand.New(rand.NewSource(7)))
		require.NoError(t, err)
		require.EqualValues(t, 3, caller.calls.Load())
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
	require.EqualValues(t, 10, caller.calls.Load())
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

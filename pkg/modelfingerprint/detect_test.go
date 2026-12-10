package modelfingerprint

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestDetectionRetriesInitializationAfterTemporaryFailure(t *testing.T) {
	if os.Getenv("MAPLE_DETECTOR_RETRY_TEST") != "1" {
		command := exec.Command(os.Args[0], "-test.run=^TestDetectionRetriesInitializationAfterTemporaryFailure$")
		command.Env = append(os.Environ(), "MAPLE_DETECTOR_RETRY_TEST=1")
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}
	directory := filepath.Join(t.TempDir(), "temporary-unavailable")
	for _, variable := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(variable, directory)
	}
	_, err := currentDetector()
	require.Error(t, err)
	require.NoError(t, os.Mkdir(directory, 0o700))
	detector, err := currentDetector()
	require.NoError(t, err)
	shared, err := currentDetector()
	require.NoError(t, err)
	require.Same(t, detector, shared)
}

type detectionFixture struct {
	answers   []string
	answer    string
	err       error
	failFirst int
	stopAfter int
	calls     int
	prompts   []string
	limits    []int
}

func (f *detectionFixture) Call(_ context.Context, _, prompt string, limit int) (string, error) {
	f.calls++
	f.prompts = append(f.prompts, prompt)
	f.limits = append(f.limits, limit)
	if f.stopAfter > 0 && f.calls > f.stopAfter {
		return "", ErrPermanentRequest
	}
	if f.calls <= f.failFirst {
		return "", errors.New("temporary fixture failure")
	}
	if f.calls <= len(f.answers) {
		return f.answers[f.calls-1], f.err
	}
	return f.answer, f.err
}

func gptSamples(t *testing.T) map[string][]lmfpd.Output {
	t.Helper()
	raw, err := os.ReadFile("testdata/dubias-gpt-samples.json")
	require.NoError(t, err)
	var values map[string][]lmfpd.Output
	require.NoError(t, common.Unmarshal(raw, &values))
	return values
}

func TestDetectionMatchesPinnedReferenceAnalysis(t *testing.T) {
	detector, err := currentDetector()
	require.NoError(t, err)
	raw, err := os.ReadFile("testdata/dubias-analysis.json")
	require.NoError(t, err)
	var data struct {
		Cases []struct {
			Name     string
			Strict   bool
			Outputs  []lmfpd.Output
			Expected lmfpd.Analysis
		}
	}
	require.NoError(t, common.Unmarshal(raw, &data))
	for _, tc := range data.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := detector.Analyze(tc.Outputs, tc.Strict)
			require.NoError(t, err)
			require.Equal(t, tc.Expected.Decision, got.Decision)
			require.Equal(t, tc.Expected.Prediction, got.Prediction)
			require.Equal(t, tc.Expected.UsedOutputs, got.UsedOutputs)
			require.Equal(t, tc.Expected.ProbabilityStatus, got.ProbabilityStatus)
			require.Equal(t, tc.Expected.Diagnostics, got.Diagnostics)
			require.Len(t, got.Results, len(tc.Expected.Results))
			for i, expected := range tc.Expected.Results {
				require.Equal(t, expected.Model, got.Results[i].Model)
				require.InDelta(t, expected.Score, got.Results[i].Score, 1e-8)
				if expected.Probability == nil {
					require.Nil(t, got.Results[i].Probability)
				} else {
					require.NotNil(t, got.Results[i].Probability)
					require.InDelta(t, *expected.Probability, *got.Results[i].Probability, 1e-8)
				}
			}
		})
	}
}

func TestDetectionStopsAtFirstValidSampleWithoutInventingConfidence(t *testing.T) {
	samples := gptSamples(t)
	caller := &detectionFixture{answer: samples["gpt-6.2-sol"][0].Text}
	result, err := Detect(context.Background(), caller, "gpt-6.1-sol")
	require.NoError(t, err)
	require.Equal(t, "gpt-6.2-sol", result.CandidateModel)
	require.Equal(t, "partial_ranking", result.Reason)
	require.Nil(t, result.Confidence)
	require.Equal(t, 1, result.UsedSamples)
	require.Equal(t, 1, caller.calls)
	require.Zero(t, caller.limits[0])
	require.NotEqual(t, "Reply with only OK.", caller.prompts[0])
}

func TestDetectionRetriesEmptySamplesThreeTimesAndStopsAfterTheFirstValidAnswer(t *testing.T) {
	caller := &detectionFixture{answer: gptSamples(t)["gpt-6.2-sol"][0].Text, failFirst: 3}
	result, err := Detect(context.Background(), caller, "gpt-6.2-sol")
	require.NoError(t, err)
	require.Equal(t, 4, caller.calls)
	require.Equal(t, 1, result.UsedSamples)
	require.Equal(t, "gpt-6.2-sol", result.CandidateModel)
}

func TestDetectionBoundsInvalidSamplesAndPermanentErrors(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		err          error
		calls        int
	}{
		{"short answer", "1, 2, 3", nil, 4},
		{"temporary request failure", "", errors.New("temporary"), 4},
		{"request rejected", "", ErrPermanentRequest, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &detectionFixture{answer: tc.answer, err: tc.err}
			result, err := Detect(context.Background(), caller, "gpt-6.2-sol")
			require.NoError(t, err)
			require.Equal(t, tc.calls, caller.calls)
			require.Empty(t, result.CandidateModel)
			require.Zero(t, result.UsedSamples)
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	caller := &detectionFixture{}
	_, err := Detect(ctx, caller, "gpt-6.2-sol")
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, caller.calls)
}

func TestDetectionRechecksMismatchTwiceAndPrefersAMatchingCandidate(t *testing.T) {
	samples := gptSamples(t)
	wrong, right := samples["gpt-6.2-astra"][0].Text, samples["gpt-6.2-sol"][0].Text
	for _, tc := range []struct {
		name    string
		answers []string
		calls   int
		matches bool
	}{
		{"first matches", []string{right}, 1, true},
		{"first recheck matches", []string{wrong, right}, 2, true},
		{"second recheck matches", []string{wrong, wrong, right}, 3, true},
		{"all mismatch", []string{wrong, wrong, wrong}, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &detectionFixture{answers: tc.answers}
			result, err := Detect(context.Background(), caller, "gpt-6.2-sol")
			require.NoError(t, err)
			require.Equal(t, tc.calls, caller.calls)
			require.Equal(t, tc.matches, ModelMeetsRequest("gpt-6.2-sol", result.CandidateModel))
			require.Equal(t, tc.calls, result.UsedSamples)
		})
	}
}

func TestDetectionPreservesValidCandidateWhenARecheckIsRejected(t *testing.T) {
	caller := &detectionFixture{answer: gptSamples(t)["gpt-6.2-astra"][0].Text, stopAfter: 1}
	result, err := Detect(context.Background(), caller, "gpt-6.2-sol")
	require.NoError(t, err)
	require.Equal(t, 2, caller.calls)
	require.Equal(t, 1, result.UsedSamples)
	require.Equal(t, "gpt-6.2-astra", result.CandidateModel)
	require.Equal(t, "partial_ranking", result.Reason)
}

func TestModelMeetsRequestComparesVersionsWithinTheSameSeries(t *testing.T) {
	for _, tc := range []struct {
		requested, identified string
		matches               bool
	}{
		{"gpt-6.1-sol", "gpt-6.2-sol", true},
		{"gpt-6.1-sol", "gpt-6-astra", true},
		{"gpt-6-astra", "gpt-6-astra", true},
		{"gpt-6.1-sol", "gpt-6-astra/6.1-sol", true},
		{"gpt-6.2-sol", "gpt-6-astra", false},
		{"gpt-6.2-astra", "gpt-6-astra", false},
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

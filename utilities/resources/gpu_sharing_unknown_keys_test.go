// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"testing"

	"github.com/kai-scheduler/api/constants"
)

const unknownNvFractionsKey = constants.NvFractionsAnnotationPrefix + "main.gpu-future.thing"

// A scheduler older than a key must keep the pod's fraction: only admission rejects unknown suffixes.
func TestParsePodGPUFractionRequest_IgnoresUnknownNvFractionsKeys(t *testing.T) {
	tests := []struct {
		name         string
		annotations  map[string]string
		wantType     FractionType
		wantMemory   string
		wantPortion  float64
		wantNotFound bool
	}{
		{
			name: "NvFractions request",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "2Gi",
				unknownNvFractionsKey: "x",
			},
			wantType:   FractionTypeNvFractions,
			wantMemory: "2Gi",
		},
		{
			name:        "legacy gpu-fraction",
			annotations: map[string]string{constants.GpuFraction: "0.5", unknownNvFractionsKey: "x"},
			wantType:    FractionTypePortion,
			wantPortion: 0.5,
		},
		{
			name:         "an unknown key alone is not a fraction request",
			annotations:  map[string]string{unknownNvFractionsKey: "x"},
			wantNotFound: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePodGPUFractionRequest(podWithAnnotations(tt.annotations))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantNotFound {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
				return
			}
			if got == nil || got.FractionType != tt.wantType || got.Portion != tt.wantPortion ||
				quantityString(got.Memory) != tt.wantMemory {
				t.Fatalf("got %+v, want type %v memory %q portion %v", got, tt.wantType, tt.wantMemory, tt.wantPortion)
			}
		})
	}
}

func TestValidateGPUFractionRequest_RejectsUnknownNvFractionsKeys(t *testing.T) {
	tests := []struct {
		name        string
		annotations map[string]string
	}{
		{"next to a memory request", map[string]string{
			constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "2Gi",
			unknownNvFractionsKey: "x",
		}},
		{"next to a legacy fraction", map[string]string{constants.GpuFraction: "0.5", unknownNvFractionsKey: "x"}},
		{"alone", map[string]string{unknownNvFractionsKey: "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorContains(t, ValidateGPUFractionRequest(podWithAnnotations(tt.annotations)),
				"invalid NvFractions annotation key")
		})
	}
}

// An empty container name is a malformed key of a suffix this version knows, not an unknown suffix: only the
// unknown ones are skipped.
func TestParsePodGPUFractionRequest_RejectsMalformedKnownKeys(t *testing.T) {
	for _, suffix := range []string{
		constants.NvFractionsMemoryRequestSuffix, constants.NvFractionsMemoryLimitSuffix,
		constants.GpuComputeSharingModeSuffix, constants.GpuComputeRequestSuffix,
	} {
		t.Run(suffix, func(t *testing.T) {
			_, err := ParsePodGPUFractionRequest(podWithAnnotations(map[string]string{
				constants.GpuFraction:                          "0.5",
				constants.NvFractionsAnnotationPrefix + suffix: "x",
			}))
			assertErrorContains(t, err, "invalid NvFractions annotation key")
		})
	}
}

// ExtractNvFractionsData stays strict for callers that validate.
func TestExtractNvFractionsData_RejectsUnknownKeys(t *testing.T) {
	_, err := ExtractNvFractionsData(podWithAnnotations(map[string]string{unknownNvFractionsKey: "x"}))
	assertErrorContains(t, err, "invalid NvFractions annotation key")
}

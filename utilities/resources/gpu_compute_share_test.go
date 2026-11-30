// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"testing"

	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kai-scheduler/api/constants"
)

func minGuaranteedKey(containerName string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + constants.GpuComputeMinGuaranteedSuffix
}

func fixedKey(containerName string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + constants.GpuComputeFixedSuffix
}

func computeAppliedKey(containerName string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + constants.GpuComputeAppliedSuffix
}

func TestParseGPUComputeShare(t *testing.T) {
	valid := map[string]int64{
		"0.5":   500,
		"0.50":  500,
		"0.500": 500,
		"0.29":  290, // 0.29 * 1000 is 289.99999999999997 as a float64
		"0.57":  570, // 0.57 * 1000 is 569.9999999999999 as a float64
		"0.001": 1,
		"0.999": 999,
		"0.125": 125,
		"0.05":  50,
	}
	for value, want := range valid {
		t.Run(value, func(t *testing.T) {
			got, err := parseGPUComputeShare("key", value)
			assert.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}

	invalid := []string{
		"0", "0.0", "0.000", "1", "1.0", "1.5", "0.1234", "abc", "", ".5", "0.",
		"-0.5", "+0.5", " 0.5", "0.5 ", "5e-1", "0,5", "00.5", "0.+5", "0.-5", "NaN",
	}
	for _, value := range invalid {
		t.Run("invalid "+value, func(t *testing.T) {
			_, err := parseGPUComputeShare("nvidia.com/container.main.gpu-compute.fixed", value)
			assertErrorContains(t, err, "gpu-compute.fixed must be a decimal in (0, 1)")
		})
	}
}

func TestExtractNvFractionsData_FixedWinsWhateverTheMapOrder(t *testing.T) {
	pod := podWithAnnotations(map[string]string{
		minGuaranteedKey("main"): "0.5",
		fixedKey("main"):         "0.3",
	})
	// Map iteration order is random, so one run can pass by luck.
	for range 20 {
		data, err := ExtractNvFractionsData(pod)
		assert.NoError(t, err)
		assert.Equal(t, &GPUComputeShare{Policy: GPUComputePolicyFixed, MilliShare: 300}, data["main"].Compute)
	}
}

func TestParsePodGPUFractionRequest_ComputeShare(t *testing.T) {
	minGuaranteed := func(milliShare int64) *GPUComputeShare {
		return &GPUComputeShare{Policy: GPUComputePolicyMinGuaranteed, MilliShare: milliShare}
	}

	tests := []struct {
		name             string
		annotations      map[string]string
		wantNil          bool
		wantFractionType FractionType
		wantNumDevices   int64
		wantCompute      *GPUComputeShare
	}{
		{
			name: "NvFractions memory request with a fixed share",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("server"):           "20Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("server"): "sm-sharing",
				fixedKey("server"): "0.3",
			},
			wantFractionType: FractionTypeNvFractions,
			wantNumDevices:   1,
			wantCompute:      &GPUComputeShare{Policy: GPUComputePolicyFixed, MilliShare: 300},
		},
		{
			name: "NvFractions memory limit only",
			annotations: map[string]string{
				CalcGpuFractionLimitAnnotationForContainer("main"): "8Gi",
				minGuaranteedKey("main"):                           "0.2",
			},
			wantFractionType: FractionTypeNvFractions,
			wantNumDevices:   1,
			wantCompute:      minGuaranteed(200),
		},
		{
			name: "legacy gpu-fraction",
			annotations: map[string]string{
				constants.GpuFraction:       "0.25",
				minGuaranteedKey("trainer"): "0.5",
			},
			wantFractionType: FractionTypePortion,
			wantNumDevices:   1,
			wantCompute:      minGuaranteed(500),
		},
		{
			name: "legacy gpu-memory",
			annotations: map[string]string{
				constants.GpuMemory:      "1024",
				minGuaranteedKey("main"): "0.1",
			},
			wantFractionType: FractionTypeMemory,
			wantNumDevices:   1,
			wantCompute:      minGuaranteed(100),
		},
		{
			name: "the share applies per device",
			annotations: map[string]string{
				constants.GpuFraction:            "0.8",
				constants.GpuFractionsNumDevices: "2",
				minGuaranteedKey("trainer"):      "0.8",
			},
			wantFractionType: FractionTypePortion,
			wantNumDevices:   2,
			wantCompute:      minGuaranteed(800),
		},
		{
			name: "memory-only fraction has no compute share",
			annotations: map[string]string{
				constants.GpuFraction: "0.5",
			},
			wantFractionType: FractionTypePortion,
			wantNumDevices:   1,
		},
		{
			name: "the applied annotation is not a compute share",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"): "1Gi",
				computeAppliedKey("main"):                     "0.25",
			},
			wantFractionType: FractionTypeNvFractions,
			wantNumDevices:   1,
		},
		{
			name: "a compute share alone is not a fraction request",
			annotations: map[string]string{
				minGuaranteedKey("main"): "0.2",
			},
			wantNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := ParsePodGPUFractionRequest(podWithAnnotations(tt.annotations))
			assert.NoError(t, err)
			if tt.wantNil {
				assert.Nil(t, req)
				return
			}
			assert.NotNil(t, req)
			assert.Equal(t, tt.wantFractionType, req.FractionType)
			assert.Equal(t, tt.wantNumDevices, req.NumDevices)
			assert.Equal(t, tt.wantCompute, req.Compute)
		})
	}
}

func TestValidateGPUFractionRequest_ComputeShare(t *testing.T) {
	type testCase struct {
		name              string
		annotations       map[string]string
		containers        []v1.Container
		wantErrContaining string
	}
	tests := []testCase{
		// Accepted.
		{
			name: "sm-sharing with a fixed share",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("server"):           "20Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("server"): "sm-sharing",
				fixedKey("server"): "0.3",
			},
			containers: containers("server"),
		},
		{
			name: "legacy gpu-fraction with min-guaranteed under the default time-slicing",
			annotations: map[string]string{
				constants.GpuFraction:       "0.25",
				minGuaranteedKey("trainer"): "0.5",
			},
			containers: containers("trainer"),
		},
		{
			name: "sm-sharing with min-guaranteed",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("worker"):           "8Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("worker"): "sm-sharing",
				minGuaranteedKey("worker"):                                "0.2",
			},
			containers: containers("worker"),
		},
		{
			name: "memory-only fraction",
			annotations: map[string]string{
				constants.GpuFraction: "0.5",
			},
			containers: containers("main"),
		},
		{
			name: "multi-device fraction with a share per device",
			annotations: map[string]string{
				constants.GpuFraction:            "0.8",
				constants.GpuFractionsNumDevices: "2",
				minGuaranteedKey("trainer"):      "0.8",
			},
			containers: containers("trainer"),
		},
		{
			name: "explicit time-slicing with min-guaranteed",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"):           "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"): "time-slicing",
				minGuaranteedKey("main"):                                "0.2",
			},
			containers: containers("main"),
		},
		{
			name: "a memory limit counts as a memory fraction",
			annotations: map[string]string{
				CalcGpuFractionLimitAnnotationForContainer("main"): "8Gi",
				minGuaranteedKey("main"):                           "0.2",
			},
			containers: containers("main"),
		},
		{
			name: "legacy gpu-memory with min-guaranteed",
			annotations: map[string]string{
				constants.GpuMemory:      "1024",
				minGuaranteedKey("main"): "0.2",
			},
			containers: containers("main"),
		},
		{
			name: "both policies under sm-sharing",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"):           "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"): "sm-sharing",
				minGuaranteedKey("main"):                                "0.5",
				fixedKey("main"):                                        "0.3",
			},
			containers: containers("main"),
		},
		{
			name: "applied written next to the request",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"):           "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"): "sm-sharing",
				fixedKey("main"):          "0.3",
				computeAppliedKey("main"): "0.375",
			},
			containers: containers("main"),
		},
		{
			name: "the compute key selects the fraction container for a legacy gpu-fraction",
			annotations: map[string]string{
				constants.GpuFraction:       "0.25",
				minGuaranteedKey("trainer"): "0.5",
			},
			containers: containers("sidecar", "trainer"),
		},
		// Needs memory.
		{
			name: "fixed with no memory fraction",
			annotations: map[string]string{
				CalcGpuComputeSharingModeAnnotationForContainer("main"): "sm-sharing",
				fixedKey("main"): "0.3",
			},
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.fixed requires a GPU memory fraction",
		},
		{
			name: "min-guaranteed with no memory fraction",
			annotations: map[string]string{
				minGuaranteedKey("main"): "0.2",
			},
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.min-guaranteed requires a GPU memory fraction",
		},
		{
			name: "min-guaranteed on a whole GPU",
			annotations: map[string]string{
				minGuaranteedKey("main"): "0.2",
			},
			containers: []v1.Container{{
				Name: "main",
				Resources: v1.ResourceRequirements{
					Limits: v1.ResourceList{constants.NvidiaGpuResource: resource.MustParse("1")},
				},
			}},
			wantErrContaining: "gpu-compute.min-guaranteed requires a GPU memory fraction",
		},
		// Mode.
		{
			name: "fixed under the default time-slicing",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"): "1Gi",
				fixedKey("main"): "0.3",
			},
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.fixed is supported only with gpu-compute.mode=sm-sharing",
		},
		{
			name: "fixed under explicit time-slicing",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"):           "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"): "time-slicing",
				fixedKey("main"): "0.3",
			},
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.fixed is supported only with gpu-compute.mode=sm-sharing",
		},
		{
			name: "both policies under time-slicing: fixed wins and is rejected",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"): "1Gi",
				minGuaranteedKey("main"):                      "0.5",
				fixedKey("main"):                              "0.3",
			},
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.fixed is supported only with gpu-compute.mode=sm-sharing",
		},
		// Container.
		{
			name: "compute key on a container other than the memory request",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"): "1Gi",
				minGuaranteedKey("sidecar"):                   "0.2",
			},
			containers:        containers("main", "sidecar"),
			wantErrContaining: "multiple containers",
		},
		{
			name: "compute key on a container other than the compute mode",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"):           "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"): "sm-sharing",
				minGuaranteedKey("sidecar"):                             "0.2",
			},
			containers:        containers("main", "sidecar"),
			wantErrContaining: "multiple containers",
		},
		{
			name: "compute key on a missing container",
			annotations: map[string]string{
				constants.GpuFraction:       "0.5",
				minGuaranteedKey("missing"): "0.2",
			},
			containers:        containers("main"),
			wantErrContaining: "not found",
		},
		{
			name: "compute key contradicts gpu-fraction-container-name",
			annotations: map[string]string{
				constants.GpuFraction:              "0.5",
				constants.GpuFractionContainerName: "main",
				minGuaranteedKey("sidecar"):        "0.2",
			},
			containers:        containers("main", "sidecar"),
			wantErrContaining: "does not match",
		},
	}

	// Range: every invalid value, for both policies.
	for _, value := range []string{"1", "1.0", "1.5", "0", "0.1234", "abc"} {
		for policy, key := range map[string]string{"min-guaranteed": minGuaranteedKey("main"), "fixed": fixedKey("main")} {
			tests = append(tests, testCase{
				name: policy + " " + value,
				annotations: map[string]string{
					CalcGpuFractionAnnotationForContainer("main"):           "1Gi",
					CalcGpuComputeSharingModeAnnotationForContainer("main"): "sm-sharing",
					key: value,
				},
				containers:        containers("main"),
				wantErrContaining: "gpu-compute." + policy + " must be a decimal in (0, 1)",
			})
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := &v1.Pod{
				ObjectMeta: metav1.ObjectMeta{Annotations: tt.annotations},
				Spec:       v1.PodSpec{Containers: tt.containers},
			}
			assertErrorContains(t, ValidateGPUFractionRequest(pod), tt.wantErrContaining)
		})
	}
}

func containers(names ...string) []v1.Container {
	result := make([]v1.Container, 0, len(names))
	for _, name := range names {
		result = append(result, v1.Container{Name: name})
	}
	return result
}

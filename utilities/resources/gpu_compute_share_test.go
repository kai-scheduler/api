// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/kai-scheduler/api/constants"
	schedulingv1alpha2 "github.com/kai-scheduler/api/scheduling/v1alpha2"
)

const (
	smSharing   = schedulingv1alpha2.GPUComputeSharingModeSMSharing
	timeSlicing = schedulingv1alpha2.GPUComputeSharingModeTimeSlicing
)

func computeKey(containerName, suffix string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + suffix
}

func requestKey(containerName string) string {
	return computeKey(containerName, constants.GpuComputeRequestSuffix)
}

func limitKey(containerName string) string {
	return computeKey(containerName, constants.GpuComputeLimitSuffix)
}

func shareableKey(containerName string) string {
	return computeKey(containerName, constants.GpuComputeShareableSuffix)
}

// ann builds an annotation map from key, value pairs.
func ann(keyValues ...string) map[string]string {
	annotations := map[string]string{}
	for i := 0; i < len(keyValues); i += 2 {
		annotations[keyValues[i]] = keyValues[i+1]
	}
	return annotations
}

// annIn is ann plus the compute mode of container "main". An empty mode leaves the default (time-slicing).
func annIn(mode schedulingv1alpha2.GPUComputeSharingMode, keyValues ...string) map[string]string {
	annotations := ann(keyValues...)
	if mode != "" {
		annotations[CalcGpuComputeSharingModeAnnotationForContainer("main")] = string(mode)
	}
	return annotations
}

func TestParseGPUComputeShare(t *testing.T) {
	valid := map[string]int64{
		"0.5":  50,
		"0.50": 50,
		"0.29": 29, // 0.29 * 100 is 28.999999999999996 as a float64
		"0.57": 57, // 0.57 * 100 is 56.99999999999999 as a float64
		"0.01": 1,
		"0.99": 99,
		"0.05": 5,
	}
	for value, want := range valid {
		t.Run(value, func(t *testing.T) {
			got, err := parseGPUComputeShare("key", value)
			assert.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}

	invalid := []string{
		"0", "0.0", "0.00", "1", "1.0", "1.5", "0.295", "0.500", "0.001", "abc", "", ".5", "0.",
		"-0.5", "+0.5", " 0.5", "0.5 ", "5e-1", "0,5", "00.5", "0.+5", "0.-5", "NaN", "3",
	}
	for _, value := range invalid {
		t.Run("invalid "+value, func(t *testing.T) {
			_, err := parseGPUComputeShare(requestKey("main"), value)
			assertErrorContains(t, err, "gpu-compute.request must be a decimal in (0, 1) under time-slicing")
		})
	}
}

// The share is read with gpuComputeShareDecimals decimals and stored in units of 1/GPUComputeShareScale. If the two
// disagree, every time-slicing request is off by a power of ten.
func TestGPUComputeShareScaleMatchesDecimals(t *testing.T) {
	assert.Equal(t, GPUComputeShareScale, int64(math.Pow10(gpuComputeShareDecimals)))
}

func TestParseGPUComputeChunks(t *testing.T) {
	valid := map[string]int64{"1": 1, "3": 3, "8": 8, "16": 16, "007": 7}
	for value, want := range valid {
		t.Run(value, func(t *testing.T) {
			got, err := parseGPUComputeChunks("key", value)
			assert.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}

	invalid := []string{
		"0", "00", "-1", "+1", "1.5", "1.0", "0.5", "abc", "", " 1", "1 ", "1e1", "0x10", "1,000",
		"99999999999999999999", // overflows int64
	}
	for _, value := range invalid {
		t.Run("invalid "+value, func(t *testing.T) {
			_, err := parseGPUComputeChunks(limitKey("main"), value)
			assertErrorContains(t, err, "gpu-compute.limit must be a positive integer number of chunks under sm-sharing")
		})
	}
}

// The valid-combinations matrix of the design, one case per cell.
func TestExtractNvFractionsData_ComputeCombinations(t *testing.T) {
	request, limit := requestKey("main"), limitKey("main")
	memory := CalcGpuFractionAnnotationForContainer("main")

	type testCase struct {
		name        string
		annotations map[string]string
		want        *GPUCompute
		wantErr     string
	}
	tests := []testCase{
		// sm-sharing: valid.
		{
			name:        "sm-sharing none is memory-only",
			annotations: annIn(smSharing, memory, "1Gi"),
		},
		{
			name:        "sm-sharing request bursts with no upper bound",
			annotations: annIn(smSharing, request, "3"),
			want:        &GPUCompute{Mode: smSharing, Request: 3},
		},
		{
			name:        "sm-sharing request equal to limit does not burst",
			annotations: annIn(smSharing, request, "3", limit, "3"),
			want:        &GPUCompute{Mode: smSharing, Request: 3, Limit: ptr.To(int64(3))},
		},
		{
			name:        "sm-sharing request below limit bursts up to the limit",
			annotations: annIn(smSharing, request, "2", limit, "4"),
			want:        &GPUCompute{Mode: smSharing, Request: 2, Limit: ptr.To(int64(4))},
		},
		{
			name:        "sm-sharing shareable is set by admission and is not read",
			annotations: annIn(smSharing, request, "2", limit, "4", shareableKey("main"), "false"),
			want:        &GPUCompute{Mode: smSharing, Request: 2, Limit: ptr.To(int64(4))},
		},
		// sm-sharing: rejected.
		{
			name:        "sm-sharing request above limit",
			annotations: annIn(smSharing, request, "4", limit, "2"),
			wantErr:     "gpu-compute.request must not exceed gpu-compute.limit",
		},
		{
			name:        "sm-sharing limit alone",
			annotations: annIn(smSharing, limit, "4"),
			wantErr:     "gpu-compute.limit requires gpu-compute.request",
		},
	}

	for _, value := range []string{"0", "1.5", "-1", "abc", "", "+1", "0.5"} {
		tests = append(tests,
			testCase{
				name:        "sm-sharing request " + value,
				annotations: annIn(smSharing, request, value),
				wantErr:     "gpu-compute.request must be a positive integer number of chunks under sm-sharing",
			},
			testCase{
				name:        "sm-sharing limit " + value,
				annotations: annIn(smSharing, request, "1", limit, value),
				wantErr:     "gpu-compute.limit must be a positive integer number of chunks under sm-sharing",
			})
	}

	// time-slicing, both explicit and by default.
	for _, mode := range []schedulingv1alpha2.GPUComputeSharingMode{"", timeSlicing} {
		suffix := " (mode " + string(mode) + ")"
		tests = append(tests,
			testCase{
				name:        "time-slicing none is memory-only" + suffix,
				annotations: annIn(mode, memory, "1Gi"),
			},
			testCase{
				name:        "time-slicing request is a fixed-point share" + suffix,
				annotations: annIn(mode, request, "0.29"),
				want:        &GPUCompute{Mode: timeSlicing, Request: 29},
			},
			testCase{
				name:        "time-slicing rejects a limit next to a request" + suffix,
				annotations: annIn(mode, request, "0.2", limit, "0.5"),
				wantErr:     "gpu-compute.limit is not supported with time-slicing; use gpu-compute.request",
			},
			testCase{
				name:        "time-slicing rejects a limit alone" + suffix,
				annotations: annIn(mode, limit, "0.5"),
				wantErr:     "gpu-compute.limit is not supported with time-slicing; use gpu-compute.request",
			})
		for _, value := range []string{"1", "1.0", "1.5", "0", "0.1234", "abc", "3"} {
			tests = append(tests, testCase{
				name:        "time-slicing request " + value + suffix,
				annotations: annIn(mode, request, value),
				wantErr:     "gpu-compute.request must be a decimal in (0, 1) under time-slicing",
			})
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExtractNvFractionsData(podWithAnnotations(tt.annotations))
			assertErrorContains(t, err, tt.wantErr)
			if tt.wantErr != "" {
				return
			}
			assert.Equal(t, tt.want, got["main"].Compute)
		})
	}
}

func TestExtractNvFractionsData_ComputeKeys(t *testing.T) {
	t.Run("a compute request on a container with no memory request", func(t *testing.T) {
		got, err := ExtractNvFractionsData(podWithAnnotations(ann(requestKey("main"), "0.2")))
		assert.NoError(t, err)
		assert.Equal(t, &GPUCompute{Mode: timeSlicing, Request: 20}, got["main"].Compute)
		assert.Nil(t, got["main"].Request)
	})

	t.Run("each container has its own mode and compute", func(t *testing.T) {
		got, err := ExtractNvFractionsData(podWithAnnotations(ann(
			CalcGpuComputeSharingModeAnnotationForContainer("a"), "sm-sharing", requestKey("a"), "2",
			requestKey("b"), "0.4",
		)))
		assert.NoError(t, err)
		assert.Equal(t, &GPUCompute{Mode: smSharing, Request: 2}, got["a"].Compute)
		assert.Equal(t, &GPUCompute{Mode: timeSlicing, Request: 40}, got["b"].Compute)
	})

	t.Run("the shareable annotation is accepted and ignored, whatever its value", func(t *testing.T) {
		for _, value := range []string{"true", "false", "abc"} {
			got, err := ExtractNvFractionsData(podWithAnnotations(ann(
				CalcGpuFractionAnnotationForContainer("main"), "1Gi", shareableKey("main"), value)))
			assert.NoError(t, err)
			assert.Nil(t, got["main"].Compute)
		}
	})

	t.Run("the compute mode is found whatever the map order", func(t *testing.T) {
		pod := podWithAnnotations(annIn(smSharing, requestKey("main"), "3"))
		// Map iteration order is random, so one run can pass by luck.
		for range 20 {
			got, err := ExtractNvFractionsData(pod)
			assert.NoError(t, err)
			assert.Equal(t, int64(3), got["main"].Compute.Request)
			assert.Equal(t, smSharing, got["main"].Compute.Mode)
		}
	})
}

func TestParsePodGPUFractionRequest_Compute(t *testing.T) {
	smBurstable := &GPUCompute{Mode: smSharing, Request: 2, Limit: ptr.To(int64(4))}
	timeSliced := func(percent int64) *GPUCompute {
		return &GPUCompute{Mode: timeSlicing, Request: percent}
	}

	tests := []struct {
		name             string
		annotations      map[string]string
		wantNil          bool
		wantFractionType FractionType
		wantNumDevices   int64
		wantCompute      *GPUCompute
	}{
		{
			name: "NvFractions memory request with a guaranteed sm-sharing request",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("server"), "20Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("server"), "sm-sharing",
				requestKey("server"), "3", limitKey("server"), "3"),
			wantFractionType: FractionTypeNvFractions,
			wantNumDevices:   1,
			wantCompute:      &GPUCompute{Mode: smSharing, Request: 3, Limit: ptr.To(int64(3))},
		},
		{
			name: "NvFractions memory limit only",
			annotations: ann(
				CalcGpuFractionLimitAnnotationForContainer("main"), "8Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"), "sm-sharing",
				requestKey("main"), "2", limitKey("main"), "4"),
			wantFractionType: FractionTypeNvFractions,
			wantNumDevices:   1,
			wantCompute:      smBurstable,
		},
		{
			name:             "legacy gpu-fraction",
			annotations:      ann(constants.GpuFraction, "0.25", requestKey("trainer"), "0.5"),
			wantFractionType: FractionTypePortion,
			wantNumDevices:   1,
			wantCompute:      timeSliced(50),
		},
		{
			name:             "legacy gpu-memory",
			annotations:      ann(constants.GpuMemory, "1024", requestKey("main"), "0.1"),
			wantFractionType: FractionTypeMemory,
			wantNumDevices:   1,
			wantCompute:      timeSliced(10),
		},
		{
			name: "the compute applies per device",
			annotations: ann(
				constants.GpuFraction, "0.8", constants.GpuFractionsNumDevices, "2",
				requestKey("trainer"), "0.8"),
			wantFractionType: FractionTypePortion,
			wantNumDevices:   2,
			wantCompute:      timeSliced(80),
		},
		{
			name:             "memory-only fraction has no compute",
			annotations:      ann(constants.GpuFraction, "0.5"),
			wantFractionType: FractionTypePortion,
			wantNumDevices:   1,
		},
		{
			name:             "the shareable annotation is not a compute request",
			annotations:      ann(CalcGpuFractionAnnotationForContainer("main"), "1Gi", shareableKey("main"), "true"),
			wantFractionType: FractionTypeNvFractions,
			wantNumDevices:   1,
		},
		{
			name:        "a compute request alone is not a fraction request",
			annotations: ann(requestKey("main"), "0.2"),
			wantNil:     true,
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

// Admission rejects compute on a container other than the memory fraction's, but the scheduler also parses pods that
// never went through it. Its compute must come from the memory fraction's container, whatever the map order.
func TestParsePodGPUFractionRequest_ComputeComesFromTheMemoryContainer(t *testing.T) {
	memoryOnA := CalcGpuFractionAnnotationForContainer("a")

	t.Run("compute on another container is not attached to the memory fraction", func(t *testing.T) {
		pod := podWithAnnotations(ann(memoryOnA, "1Gi", requestKey("b"), "0.4"))
		for range 30 {
			req, err := ParsePodGPUFractionRequest(pod)
			assert.NoError(t, err)
			assert.Nil(t, req.Compute)
		}
	})

	t.Run("the memory container's compute wins over another container's", func(t *testing.T) {
		pod := podWithAnnotations(ann(memoryOnA, "1Gi", requestKey("a"), "0.2", requestKey("b"), "0.4"))
		for range 30 {
			req, err := ParsePodGPUFractionRequest(pod)
			assert.NoError(t, err)
			assert.Equal(t, &GPUCompute{Mode: timeSlicing, Request: 20}, req.Compute)
		}
	})

	t.Run("a legacy gpu-fraction with compute on two containers has no compute", func(t *testing.T) {
		pod := podWithAnnotations(ann(constants.GpuFraction, "0.5", requestKey("a"), "0.2", requestKey("b"), "0.4"))
		for range 30 {
			req, err := ParsePodGPUFractionRequest(pod)
			assert.NoError(t, err)
			assert.Equal(t, 0.5, req.Portion)
			assert.Nil(t, req.Compute)
		}
	})
}

func TestValidateGPUFractionRequest_Compute(t *testing.T) {
	type testCase struct {
		name              string
		annotations       map[string]string
		containers        []v1.Container
		wantErrContaining string
	}
	tests := []testCase{
		// Accepted.
		{
			name: "sm-sharing guaranteed",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("server"), "20Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("server"), "sm-sharing",
				requestKey("server"), "3", limitKey("server"), "3"),
			containers: containers("server"),
		},
		{
			name: "sm-sharing burstable with a ceiling",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("worker"), "8Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("worker"), "sm-sharing",
				requestKey("worker"), "2", limitKey("worker"), "4"),
			containers: containers("worker"),
		},
		{
			name: "sm-sharing burstable with no ceiling",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("worker"), "8Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("worker"), "sm-sharing",
				requestKey("worker"), "2"),
			containers: containers("worker"),
		},
		{
			name:        "legacy gpu-fraction with a request under the default time-slicing",
			annotations: ann(constants.GpuFraction, "0.25", requestKey("trainer"), "0.5"),
			containers:  containers("trainer"),
		},
		{
			name: "explicit time-slicing with a request",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("main"), "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"), "time-slicing",
				requestKey("main"), "0.2"),
			containers: containers("main"),
		},
		{
			name:        "memory-only fraction",
			annotations: ann(constants.GpuFraction, "0.5"),
			containers:  containers("main"),
		},
		{
			name: "multi-device fraction with compute per device",
			annotations: ann(
				constants.GpuFraction, "0.8", constants.GpuFractionsNumDevices, "2",
				CalcGpuComputeSharingModeAnnotationForContainer("trainer"), "sm-sharing",
				requestKey("trainer"), "6", limitKey("trainer"), "6"),
			containers: containers("trainer"),
		},
		{
			name:        "a memory limit counts as a memory fraction",
			annotations: ann(CalcGpuFractionLimitAnnotationForContainer("main"), "8Gi", requestKey("main"), "0.2"),
			containers:  containers("main"),
		},
		{
			name:        "legacy gpu-memory with a request",
			annotations: ann(constants.GpuMemory, "1024", requestKey("main"), "0.2"),
			containers:  containers("main"),
		},
		{
			name:        "the compute key selects the fraction container for a legacy gpu-fraction",
			annotations: ann(constants.GpuFraction, "0.25", requestKey("trainer"), "0.5"),
			containers:  containers("sidecar", "trainer"),
		},
		{
			name: "an admission-set shareable is accepted",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("main"), "1Gi",
				requestKey("main"), "0.3", shareableKey("main"), "false"),
			containers: containers("main"),
		},
		// Rules of the combinations matrix are enforced by the shared validation.
		{
			name: "limit under time-slicing",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("main"), "1Gi",
				requestKey("main"), "0.2", limitKey("main"), "0.5"),
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.limit is not supported with time-slicing; use gpu-compute.request",
		},
		{
			name: "sm-sharing limit without a request",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("main"), "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"), "sm-sharing",
				limitKey("main"), "4"),
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.limit requires gpu-compute.request",
		},
		// Needs memory.
		{
			name:              "request with no memory fraction",
			annotations:       ann(requestKey("main"), "0.2"),
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.request requires a GPU memory fraction",
		},
		{
			name: "sm-sharing request and limit with no memory fraction",
			annotations: ann(
				CalcGpuComputeSharingModeAnnotationForContainer("main"), "sm-sharing",
				requestKey("main"), "3", limitKey("main"), "3"),
			containers:        containers("main"),
			wantErrContaining: "gpu-compute.request requires a GPU memory fraction",
		},
		{
			name:        "request on a whole GPU",
			annotations: ann(requestKey("main"), "0.2"),
			containers: []v1.Container{{
				Name: "main",
				Resources: v1.ResourceRequirements{
					Limits: v1.ResourceList{constants.NvidiaGpuResource: resource.MustParse("1")},
				},
			}},
			wantErrContaining: "gpu-compute.request requires a GPU memory fraction",
		},
		// Container.
		{
			name: "compute key on a container other than the memory request",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("main"), "1Gi",
				requestKey("sidecar"), "0.2"),
			containers:        containers("main", "sidecar"),
			wantErrContaining: "multiple containers",
		},
		{
			name: "compute key on a container other than the compute mode",
			annotations: ann(
				CalcGpuFractionAnnotationForContainer("main"), "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"), "sm-sharing",
				requestKey("sidecar"), "0.2"),
			containers:        containers("main", "sidecar"),
			wantErrContaining: "multiple containers",
		},
		{
			name:              "compute key on a pod with no containers",
			annotations:       ann(constants.GpuFraction, "0.5", requestKey("main"), "0.2"),
			wantErrContaining: "not found",
		},
		{
			name:              "compute key on a missing container",
			annotations:       ann(constants.GpuFraction, "0.5", requestKey("missing"), "0.2"),
			containers:        containers("main"),
			wantErrContaining: "not found",
		},
		{
			name: "compute key contradicts gpu-fraction-container-name",
			annotations: ann(
				constants.GpuFraction, "0.5", constants.GpuFractionContainerName, "main",
				requestKey("sidecar"), "0.2"),
			containers:        containers("main", "sidecar"),
			wantErrContaining: "does not match",
		},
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

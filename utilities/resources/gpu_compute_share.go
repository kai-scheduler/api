// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"fmt"
	"strconv"
	"strings"

	v1 "k8s.io/api/core/v1"

	"github.com/kai-scheduler/api/constants"
	schedulingv1alpha2 "github.com/kai-scheduler/api/scheduling/v1alpha2"
)

// GPUComputeShareScale is the number of units in one whole GPU of time-slicing compute: whole percents, the unit MPS
// weights servers in (--timeslice-pct). It must be a power of ten: a share is read with as many decimals as the scale
// has zeros.
const GPUComputeShareScale int64 = 100

var gpuComputeShareDecimals = len(strconv.FormatInt(GPUComputeShareScale, 10)) - 1

// GPUCompute is the compute a container requested on top of its GPU memory fraction. A container with no compute keys
// has a nil *GPUCompute.
type GPUCompute struct {
	// Mode is the unit of Request and Limit: chunks under sm-sharing, 1/GPUComputeShareScale of a GPU under
	// time-slicing. It defaults to time-slicing.
	Mode schedulingv1alpha2.GPUComputeSharingMode
	// Request is never zero. Under time-slicing 0.29 is 29.
	Request int64
	// Limit is nil when there is no upper bound; it is always nil under time-slicing.
	Limit *int64
}

// rawGPUCompute holds annotation values until the container's mode is known, since the mode decides how they are read.
type rawGPUCompute struct {
	request, limit *string
}

func gpuComputeAnnotationKey(containerName, suffix string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + suffix
}

// newGPUCompute reads a container's compute annotations according to its mode (time-slicing when nil).
func newGPUCompute(
	containerName string, computeMode *schedulingv1alpha2.GPUComputeSharingMode, raw rawGPUCompute,
) (*GPUCompute, error) {
	mode := schedulingv1alpha2.GPUComputeSharingModeTimeSlicing
	if computeMode != nil {
		mode = *computeMode
	}
	requestKey := gpuComputeAnnotationKey(containerName, constants.GpuComputeRequestSuffix)
	limitKey := gpuComputeAnnotationKey(containerName, constants.GpuComputeLimitSuffix)
	requestName := strings.TrimPrefix(constants.GpuComputeRequestSuffix, ".")

	if mode != schedulingv1alpha2.GPUComputeSharingModeSMSharing && raw.limit != nil {
		return nil, fmt.Errorf("%s is not supported with time-slicing; use %s", limitKey, requestName)
	}
	if raw.request == nil {
		return nil, fmt.Errorf("%s requires %s", limitKey, requestName)
	}

	compute := &GPUCompute{Mode: mode}
	var err error
	if mode != schedulingv1alpha2.GPUComputeSharingModeSMSharing {
		compute.Request, err = parseGPUComputeShare(requestKey, *raw.request)
		return compute, err
	}

	if compute.Request, err = parseGPUComputeChunks(requestKey, *raw.request); err != nil {
		return nil, err
	}
	if raw.limit != nil {
		limit, err := parseGPUComputeChunks(limitKey, *raw.limit)
		if err != nil {
			return nil, err
		}
		if compute.Request > limit {
			return nil, fmt.Errorf("%s must not exceed %s", requestKey, strings.TrimPrefix(constants.GpuComputeLimitSuffix, "."))
		}
		compute.Limit = &limit
	}
	return compute, nil
}

// parseGPUComputeShare parses a time-slicing share in (0, 1) into fixed-point units without going through a float.
func parseGPUComputeShare(annotationKey, value string) (int64, error) {
	digits, found := strings.CutPrefix(value, "0.")
	if found && len(digits) > 0 && len(digits) <= gpuComputeShareDecimals &&
		strings.TrimLeft(digits, "0123456789") == "" {
		share, err := strconv.ParseInt(digits+strings.Repeat("0", gpuComputeShareDecimals-len(digits)), 10, 64)
		if err == nil && share > 0 {
			return share, nil
		}
	}
	return 0, fmt.Errorf("%s must be a decimal in (0, 1) under time-slicing with at most %d decimal places, got %q",
		annotationKey, gpuComputeShareDecimals, value)
}

// parseGPUComputeChunks parses an sm-sharing amount: a positive integer number of chunks.
func parseGPUComputeChunks(annotationKey, value string) (int64, error) {
	// ParseInt alone would also accept a sign.
	if value != "" && strings.TrimLeft(value, "0123456789") == "" {
		if chunks, err := strconv.ParseInt(value, 10, 64); err == nil && chunks > 0 {
			return chunks, nil
		}
	}
	return 0, fmt.Errorf("%s must be a positive integer number of chunks under sm-sharing, got %q", annotationKey, value)
}

// getGPUCompute returns the pod's compute for the legacy memory forms, where no annotation names the memory container.
// Compute on more than one container is ambiguous: admission rejects it, and the scheduler, which also parses pods
// admission never checked, treats it as no compute rather than picking a container by map order.
func getGPUCompute(nvFractionsData map[string]NvFractionsContainerRequest) *GPUCompute {
	var found *GPUCompute
	for _, containerData := range nvFractionsData {
		if containerData.Compute == nil {
			continue
		}
		if found != nil {
			return nil
		}
		found = containerData.Compute
	}
	return found
}

// validateGPUCompute rejects compute that can never be honoured given the rest of the pod.
func validateGPUCompute(
	pod *v1.Pod, req *PodGPUFractionRequest, nvFractionsData map[string]NvFractionsContainerRequest,
) error {
	for containerName, containerData := range nvFractionsData {
		if containerData.Compute == nil {
			continue
		}
		requestKey := gpuComputeAnnotationKey(containerName, constants.GpuComputeRequestSuffix)

		if req == nil {
			return fmt.Errorf("%s requires a GPU memory fraction "+
				"(gpu-fraction, gpu-memory, .gpu-memory.request or .gpu-memory.limit)", requestKey)
		}
		// Resolving the fraction container also rejects compute on another or a missing container.
		if _, err := GetFractionContainerRef(pod); err != nil {
			return err
		}
	}
	return nil
}

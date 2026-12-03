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

// GPUComputePolicy is how a container's share of GPU compute is enforced.
type GPUComputePolicy string

const (
	// GPUComputePolicyMinGuaranteed is a floor: the container may burst into idle compute.
	GPUComputePolicyMinGuaranteed GPUComputePolicy = "min-guaranteed"
	// GPUComputePolicyFixed is an exact share that never bursts. Supported only with sm-sharing.
	GPUComputePolicyFixed GPUComputePolicy = "fixed"
)

const (
	// GPUComputeShareScale is the number of fixed-point units in one whole GPU of compute.
	GPUComputeShareScale int64 = 1000
	// gpuComputeShareDecimals must stay log10(GPUComputeShareScale).
	gpuComputeShareDecimals = 3
)

// GPUComputeShare is a requested share of one GPU's compute.
type GPUComputeShare struct {
	Policy GPUComputePolicy
	// MilliShare is the share in units of 1/GPUComputeShareScale of a GPU, between 1 and GPUComputeShareScale-1.
	MilliShare int64
}

func (s GPUComputeShare) annotationSuffix() string {
	if s.Policy == GPUComputePolicyFixed {
		return constants.GpuComputeFixedSuffix
	}
	return constants.GpuComputeMinGuaranteedSuffix
}

func isGpuComputeAppliedAnnotation(annotationKey string) bool {
	return strings.HasSuffix(annotationKey, constants.GpuComputeAppliedSuffix)
}

// parseGPUComputeShare parses a share in (0, 1) with at most 3 decimal places into fixed-point units.
// It never goes through a float, so "0.29" is exactly 290.
func parseGPUComputeShare(annotationKey, value string) (int64, error) {
	digits, found := strings.CutPrefix(value, "0.")
	if found && len(digits) > 0 && len(digits) <= gpuComputeShareDecimals &&
		strings.TrimLeft(digits, "0123456789") == "" {
		share, err := strconv.ParseInt(digits+strings.Repeat("0", gpuComputeShareDecimals-len(digits)), 10, 64)
		if err == nil && share > 0 {
			return share, nil
		}
	}
	return 0, fmt.Errorf("%s must be a decimal in (0, 1) with at most %d decimal places, got %q",
		annotationKey, gpuComputeShareDecimals, value)
}

// getGPUComputeShare returns the pod's compute share, or nil if it has none.
func getGPUComputeShare(nvFractionsData map[string]NvFractionsContainerRequest) *GPUComputeShare {
	// ponytail: first share found; validateGPUComputeShare rejects shares on more than one container.
	for _, containerData := range nvFractionsData {
		if containerData.Compute != nil {
			return containerData.Compute
		}
	}
	return nil
}

// validateGPUComputeShare rejects compute shares that can never be honoured. The value range is checked
// earlier, when the annotations are parsed.
func validateGPUComputeShare(pod *v1.Pod, req *PodGPUFractionRequest) error {
	nvFractionsData, err := ExtractNvFractionsData(pod)
	if err != nil {
		return err
	}
	for containerName, containerData := range nvFractionsData {
		if containerData.Compute == nil {
			continue
		}
		annotationKey := constants.NvFractionsAnnotationPrefix + containerName + containerData.Compute.annotationSuffix()

		if req == nil {
			return fmt.Errorf("%s requires a GPU memory fraction (gpu-fraction, gpu-memory or .gpu-memory.request)",
				annotationKey)
		}
		if containerData.Compute.Policy == GPUComputePolicyFixed &&
			(containerData.ComputeMode == nil ||
				*containerData.ComputeMode != schedulingv1alpha2.GPUComputeSharingModeSMSharing) {
			return fmt.Errorf("%s is supported only with gpu-compute.mode=sm-sharing", annotationKey)
		}
		// ponytail: the nvidia.com/container.<c> keys select the fraction container, so resolving it already
		// rejects a compute key on another container, on a missing one, or one contradicting
		// gpu-fraction-container-name.
		if _, err := GetFractionContainerRef(pod); err != nil {
			return err
		}
	}
	return nil
}

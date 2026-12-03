// Copyright 2025 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"fmt"
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/kai-scheduler/api/constants"
	schedulingv1alpha2 "github.com/kai-scheduler/api/scheduling/v1alpha2"
)

type nvFractionsAnnotationType int

const (
	nvFractionsRequestAnnotation nvFractionsAnnotationType = iota
	nvFractionsLimitAnnotation
	nvFractionsDevicesAnnotation
	nvFractionsComputeModeAnnotation
	nvFractionsComputeMinGuaranteedAnnotation
	nvFractionsComputeFixedAnnotation
	nvFractionsComputeAppliedAnnotation
)

// nvFractionsAnnotationSuffixes lists every known nvidia.com/container.<c> suffix; any other suffix is invalid.
var nvFractionsAnnotationSuffixes = []struct {
	suffix         string
	annotationType nvFractionsAnnotationType
}{
	{constants.NvFractionsMemoryRequestSuffix, nvFractionsRequestAnnotation},
	{constants.NvFractionsMemoryLimitSuffix, nvFractionsLimitAnnotation},
	{constants.NvFractionsVisibleDevicesSuffix, nvFractionsDevicesAnnotation},
	{constants.GpuComputeSharingModeSuffix, nvFractionsComputeModeAnnotation},
	{constants.GpuComputeMinGuaranteedSuffix, nvFractionsComputeMinGuaranteedAnnotation},
	{constants.GpuComputeFixedSuffix, nvFractionsComputeFixedAnnotation},
	{constants.GpuComputeAppliedSuffix, nvFractionsComputeAppliedAnnotation},
}

func CalcGpuFractionAnnotationForContainer(containerName string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + constants.NvFractionsMemoryRequestSuffix
}

func CalcGpuFractionLimitAnnotationForContainer(containerName string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + constants.NvFractionsMemoryLimitSuffix
}

func CalcGpuVisibleDevicesAnnotationForContainer(containerName string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + constants.NvFractionsVisibleDevicesSuffix
}

func ExtractNvFractionsData(pod *v1.Pod) (map[string]NvFractionsContainerRequest, error) {
	fractionsData := make(map[string]NvFractionsContainerRequest)
	for annotationKey, annotationValue := range pod.Annotations {
		if !strings.HasPrefix(annotationKey, constants.NvFractionsAnnotationPrefix) {
			continue
		}
		if isNvFractionsDeviceListAnnotation(annotationKey) || isGpuComputeAppliedAnnotation(annotationKey) {
			continue
		}

		containerName, annotationType, err := parseNvFractionsAnnotationKey(annotationKey)
		if err != nil {
			return nil, err
		}

		containerData := fractionsData[containerName]
		if annotationType == nvFractionsComputeModeAnnotation {
			if !IsValidGPUComputeSharingMode(annotationValue) {
				return nil, fmt.Errorf("invalid NvFractions compute mode: %s", annotationValue)
			}
			mode := schedulingv1alpha2.GPUComputeSharingMode(annotationValue)
			containerData.ComputeMode = &mode
			fractionsData[containerName] = containerData
			continue
		}
		switch annotationType {
		case nvFractionsRequestAnnotation:
			gpuMemory, err := parseNvFractionsAnnotationValue(annotationKey, annotationValue)
			if err != nil {
				return nil, err
			}
			containerData.Request = &gpuMemory
		case nvFractionsLimitAnnotation:
			gpuMemory, err := parseNvFractionsAnnotationValue(annotationKey, annotationValue)
			if err != nil {
				return nil, err
			}
			containerData.Limit = &gpuMemory
		case nvFractionsComputeMinGuaranteedAnnotation, nvFractionsComputeFixedAnnotation:
			share, err := parseGPUComputeShare(annotationKey, annotationValue)
			if err != nil {
				return nil, err
			}
			policy := GPUComputePolicyMinGuaranteed
			if annotationType == nvFractionsComputeFixedAnnotation {
				policy = GPUComputePolicyFixed
			}
			// fixed wins over min-guaranteed, whatever order the map yields them in.
			if containerData.Compute == nil || policy == GPUComputePolicyFixed {
				containerData.Compute = &GPUComputeShare{Policy: policy, MilliShare: share}
			}
		}

		defaultRequestFromLimit(&containerData)
		fractionsData[containerName] = containerData
	}
	return fractionsData, nil
}

func getNvFractionData(nvFractionsData map[string]NvFractionsContainerRequest) *NvFractionsContainerRequest {
	for _, containerData := range nvFractionsData {
		if containerData.Request != nil {
			return &containerData
		}
	}
	return nil
}

// isNvFractionsDeviceListAnnotation reports whether annotationKey is the
// device-list annotation. It shares the NvFractions prefix but, unlike
// request/limit/compute-mode, isn't part of the customer's fractional GPU
// request - it's written by the binder after scheduling - so it must be
// skipped here rather than treated as an invalid key.
func isNvFractionsDeviceListAnnotation(annotationKey string) bool {
	return strings.HasSuffix(annotationKey, constants.NvFractionsVisibleDevicesSuffix)
}

func parseNvFractionsAnnotationKey(annotationKey string) (string, nvFractionsAnnotationType, error) {
	containerNameWithSuffix := strings.TrimPrefix(annotationKey, constants.NvFractionsAnnotationPrefix)
	for _, known := range nvFractionsAnnotationSuffixes {
		containerName, found := strings.CutSuffix(containerNameWithSuffix, known.suffix)
		if !found {
			continue
		}
		if containerName == "" {
			return "", 0, fmt.Errorf("invalid NvFractions annotation key: %s", annotationKey)
		}
		return containerName, known.annotationType, nil
	}
	return "", 0, fmt.Errorf("invalid NvFractions annotation key: %s", annotationKey)
}

func parseNvFractionsAnnotationValue(annotationKey, annotationValue string) (resource.Quantity, error) {
	gpuMemory, err := resource.ParseQuantity(annotationValue)
	if err != nil || gpuMemory.Sign() <= 0 {
		return resource.Quantity{}, fmt.Errorf(
			"%s annotation value must be a valid Kubernetes memory quantity greater than 0", annotationKey,
		)
	}
	return gpuMemory, nil
}

func defaultRequestFromLimit(containerData *NvFractionsContainerRequest) {
	if containerData.Request != nil || containerData.Limit == nil {
		return
	}
	limitCopy := *containerData.Limit
	containerData.Request = &limitCopy
}

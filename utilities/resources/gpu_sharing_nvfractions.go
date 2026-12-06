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
	nvFractionsComputeRequestAnnotation
	nvFractionsComputeLimitAnnotation
	nvFractionsComputeShareableAnnotation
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
	{constants.GpuComputeRequestSuffix, nvFractionsComputeRequestAnnotation},
	{constants.GpuComputeLimitSuffix, nvFractionsComputeLimitAnnotation},
	{constants.GpuComputeShareableSuffix, nvFractionsComputeShareableAnnotation},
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

// ExtractNvFractionsData parses the pod's nvidia.com/container.<c>.* annotations and rejects any unknown suffix.
// Validation uses it. Scheduling paths skip unknown suffixes instead (see ParsePodGPUFractionRequest).
func ExtractNvFractionsData(pod *v1.Pod) (map[string]NvFractionsContainerRequest, error) {
	return extractNvFractionsData(pod, false)
}

// extractNvFractionsData is ExtractNvFractionsData, optionally skipping unknown suffixes. A skipped key is one this
// version does not know yet: skipping it keeps the pod's known fraction instead of dropping the whole request.
func extractNvFractionsData(pod *v1.Pod, skipUnknownSuffixes bool) (map[string]NvFractionsContainerRequest, error) {
	fractionsData := make(map[string]NvFractionsContainerRequest)
	rawCompute := make(map[string]rawGPUCompute)
	for annotationKey, annotationValue := range pod.Annotations {
		if !strings.HasPrefix(annotationKey, constants.NvFractionsAnnotationPrefix) {
			continue
		}
		if skipUnknownSuffixes && !hasKnownNvFractionsSuffix(annotationKey) {
			continue
		}

		// A key of a known suffix that is still malformed, such as an empty container name, is an error either way.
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
		case nvFractionsDevicesAnnotation, nvFractionsComputeAppliedAnnotation:
			// Not part of the customer's request: the binder writes the device list after scheduling, and
			// gpu-fractioning writes the applied share. Never read their values.
			continue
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
		case nvFractionsComputeRequestAnnotation, nvFractionsComputeLimitAnnotation,
			nvFractionsComputeShareableAnnotation:
			// Read after the loop, once the container's compute mode is known.
			raw := rawCompute[containerName]
			switch annotationType {
			case nvFractionsComputeRequestAnnotation:
				raw.request = &annotationValue
			case nvFractionsComputeLimitAnnotation:
				raw.limit = &annotationValue
			default:
				raw.shareable = &annotationValue
			}
			rawCompute[containerName] = raw
		}

		defaultRequestFromLimit(&containerData)
		fractionsData[containerName] = containerData
	}

	for containerName, raw := range rawCompute {
		containerData := fractionsData[containerName]
		compute, err := newGPUCompute(containerName, containerData.ComputeMode, raw)
		if err != nil {
			return nil, err
		}
		containerData.Compute = compute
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

// hasKnownNvFractionsSuffix reports whether annotationKey ends in a suffix this version knows.
func hasKnownNvFractionsSuffix(annotationKey string) bool {
	for _, known := range nvFractionsAnnotationSuffixes {
		if strings.HasSuffix(annotationKey, known.suffix) {
			return true
		}
	}
	return false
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

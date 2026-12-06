// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-logr/logr"
	v1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/kai-scheduler/api/constants"
	schedulingv1alpha2 "github.com/kai-scheduler/api/scheduling/v1alpha2"
)

// GPUComputeQoS is the compute quality-of-service class of a container, with the Kubernetes meaning.
type GPUComputeQoS string

const (
	GPUComputeQoSGuaranteed GPUComputeQoS = "Guaranteed"
	GPUComputeQoSBurstable  GPUComputeQoS = "Burstable"
	GPUComputeQoSBestEffort GPUComputeQoS = "BestEffort"
)

// GPUComputeShareScale is the number of fixed-point units in one whole GPU of time-slicing compute. It must be a
// power of ten: a share is read with as many decimals as the scale has zeros.
const GPUComputeShareScale int64 = 1000

var gpuComputeShareDecimals = len(strconv.FormatInt(GPUComputeShareScale, 10)) - 1

// GPUCompute is the compute a container requested on top of its GPU memory fraction. A container with no compute keys
// has a nil *GPUCompute.
type GPUCompute struct {
	// Mode is the unit of Request and Limit: chunks under sm-sharing, 1/GPUComputeShareScale of a GPU under
	// time-slicing. It defaults to time-slicing.
	Mode schedulingv1alpha2.GPUComputeSharingMode
	// Request is never zero. Under time-slicing 0.29 is 290.
	Request int64
	// Limit is nil when there is no upper bound; it is always nil under time-slicing.
	Limit *int64
	// Shareable defaults to true and is always true under time-slicing.
	Shareable bool
}

// QoS derives the compute QoS class from Request and Limit. It is safe to call on a nil receiver, which is BestEffort.
func (c *GPUCompute) QoS() GPUComputeQoS {
	switch {
	case c == nil:
		return GPUComputeQoSBestEffort
	case c.Limit != nil && *c.Limit == c.Request:
		return GPUComputeQoSGuaranteed
	default:
		return GPUComputeQoSBurstable
	}
}

// rawGPUCompute holds annotation values until the container's mode is known, since the mode decides how they are read.
type rawGPUCompute struct {
	request, limit, shareable *string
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
	shareableKey := gpuComputeAnnotationKey(containerName, constants.GpuComputeShareableSuffix)
	requestName := strings.TrimPrefix(constants.GpuComputeRequestSuffix, ".")

	if mode != schedulingv1alpha2.GPUComputeSharingModeSMSharing && raw.limit != nil {
		return nil, fmt.Errorf("%s is not supported with time-slicing; use %s", limitKey, requestName)
	}
	if raw.request == nil {
		if raw.limit != nil {
			return nil, fmt.Errorf("%s requires %s", limitKey, requestName)
		}
		return nil, fmt.Errorf("%s requires %s", shareableKey, requestName)
	}

	compute := &GPUCompute{Mode: mode, Shareable: true}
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
	if raw.shareable != nil {
		switch *raw.shareable {
		case "true":
		case "false":
			compute.Shareable = false
		default:
			return nil, fmt.Errorf("%s must be true or false, got %q", shareableKey, *raw.shareable)
		}
		// Capacity a Burstable container borrows can be taken back only from shareable partitions.
		if !compute.Shareable && compute.QoS() != GPUComputeQoSGuaranteed {
			return nil, fmt.Errorf("%s=false is allowed only when request equals limit", shareableKey)
		}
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
// validateGPUCompute rejects compute on more than one container, so the first one found is the only one.
func getGPUCompute(nvFractionsData map[string]NvFractionsContainerRequest) *GPUCompute {
	for _, containerData := range nvFractionsData {
		if containerData.Compute != nil {
			return containerData.Compute
		}
	}
	return nil
}

// validateGPUCompute rejects compute that can never be honoured given the rest of the pod.
func validateGPUCompute(pod *v1.Pod, req *PodGPUFractionRequest) error {
	nvFractionsData, err := ExtractNvFractionsData(pod)
	if err != nil {
		return err
	}
	for containerName, containerData := range nvFractionsData {
		if containerData.Compute == nil {
			continue
		}
		requestKey := gpuComputeAnnotationKey(containerName, constants.GpuComputeRequestSuffix)

		if req == nil {
			return fmt.Errorf("%s requires a GPU memory fraction (gpu-fraction, gpu-memory or .gpu-memory.request)",
				requestKey)
		}
		// Resolving the fraction container also rejects compute on another or a missing container.
		if _, err := GetFractionContainerRef(pod); err != nil {
			return err
		}
		shareableKey := gpuComputeAnnotationKey(containerName, constants.GpuComputeShareableSuffix)
		if _, set := pod.Annotations[shareableKey]; set &&
			containerData.Compute.Mode == schedulingv1alpha2.GPUComputeSharingModeTimeSlicing {
			logShareableIgnored(log.Log.WithName("gpu-compute"), shareableKey)
		}
	}
	return nil
}

func logShareableIgnored(logger logr.Logger, annotationKey string) {
	logger.V(4).Info("Ignoring gpu-compute.shareable: it has no meaning under time-slicing", "annotation", annotationKey)
}

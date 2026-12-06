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
	// GPUComputeQoSGuaranteed is request == limit: the container gets exactly its compute and never bursts.
	GPUComputeQoSGuaranteed GPUComputeQoS = "Guaranteed"
	// GPUComputeQoSBurstable is a request alone or request < limit: a floor, with room to burst into idle compute.
	GPUComputeQoSBurstable GPUComputeQoS = "Burstable"
	// GPUComputeQoSBestEffort is a memory-only container: no compute guarantee, it runs on what the guarantees
	// leave.
	GPUComputeQoSBestEffort GPUComputeQoS = "BestEffort"
)

// GPUComputeShareScale is the number of fixed-point units in one whole GPU of time-slicing compute. It must be a
// power of ten: a share is read with as many decimals as the scale has zeros.
const GPUComputeShareScale int64 = 1000

// gpuComputeShareDecimals is log10(GPUComputeShareScale), the most decimals a time-slicing share may have.
var gpuComputeShareDecimals = len(strconv.FormatInt(GPUComputeShareScale, 10)) - 1

// GPUCompute is the compute a container requested on top of its GPU memory fraction. It is modelled on Kubernetes
// request and limit.
//
// Mode is carried, resolved, because it is the unit of Request and Limit: the same number means chunks under
// sm-sharing and thousandths of a GPU under time-slicing. A consumer such as the scheduler's compute ledger needs it
// to know which of the two it is adding up, and cannot look it up elsewhere: the pod's mode annotation is
// optional and defaults to time-slicing.
//
// QoS is not stored: it follows from Request and Limit, so a stored class could only disagree with them. A
// container with no compute keys at all has a nil *GPUCompute, which QoS reports as BestEffort. Call QoS on the
// pointer without checking for nil first.
type GPUCompute struct {
	// Mode is the compute sharing mode of the container: time-slicing unless gpu-compute.mode says otherwise.
	Mode schedulingv1alpha2.GPUComputeSharingMode
	// Request is the compute the container is always entitled to, never zero. Under sm-sharing it is a whole number
	// of chunks. Under time-slicing it is a share of the GPU in units of 1/GPUComputeShareScale, so 0.29 is 290.
	// Only the request is accounted.
	Request int64
	// Limit is the most compute the container may use, in chunks. Nil means no upper bound. sm-sharing only: there
	// is no cap under time-slicing, where it is always nil.
	Limit *int64
	// Shareable lets the container's partition lend its idle SMs. It defaults to true, and is always true under
	// time-slicing, where the setting has no meaning.
	Shareable bool
}

// QoS derives the compute QoS class. It is safe to call on a nil receiver.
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

// rawGPUCompute holds a container's compute annotation values until its compute mode is known. The mode decides how
// the values are read, and annotations arrive in map order, so they cannot be parsed one by one.
type rawGPUCompute struct {
	request, limit, shareable *string
}

func gpuComputeAnnotationKey(containerName, suffix string) string {
	return constants.NvFractionsAnnotationPrefix + containerName + suffix
}

// newGPUCompute reads a container's compute annotations according to its mode (time-slicing when nil) and applies
// the rules that need only the container's own keys. Rules that need the rest of the pod are in
// validateGPUCompute.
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
		// shareable has no meaning under time-slicing: it is ignored, whatever it says.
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

// parseGPUComputeShare parses a time-slicing share in (0, 1) with at most 3 decimal places into fixed-point units.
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

// getGPUCompute returns the pod's compute, or nil if it has none. Only for the legacy memory forms, where no
// annotation names the memory container: with an NvFractions memory request, use that container's own Compute.
func getGPUCompute(nvFractionsData map[string]NvFractionsContainerRequest) *GPUCompute {
	// ponytail: first compute found, in map order; validateGPUCompute rejects compute on more than one container.
	for _, containerData := range nvFractionsData {
		if containerData.Compute != nil {
			return containerData.Compute
		}
	}
	return nil
}

// validateGPUCompute rejects compute that can never be honoured and needs the rest of the pod to tell. The
// container's own keys are checked earlier, when the annotations are parsed.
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
		// ponytail: the nvidia.com/container.<c> keys select the fraction container, so resolving it already
		// rejects a compute key on another container, on a missing one, or one contradicting
		// gpu-fraction-container-name.
		if _, err := GetFractionContainerRef(pod); err != nil {
			return err
		}
		shareableKey := gpuComputeAnnotationKey(containerName, constants.GpuComputeShareableSuffix)
		if _, set := pod.Annotations[shareableKey]; set &&
			containerData.Compute.Mode == schedulingv1alpha2.GPUComputeSharingModeTimeSlicing {
			// Not an error: the design says shareable is ignored under time-slicing.
			logShareableIgnored(log.Log.WithName("gpu-compute"), shareableKey)
		}
	}
	return nil
}

// logShareableIgnored is a hint for debugging a workload, so it is verbose. It runs on every admission.
func logShareableIgnored(logger logr.Logger, annotationKey string) {
	logger.V(4).Info("Ignoring gpu-compute.shareable: it has no meaning under time-slicing", "annotation", annotationKey)
}

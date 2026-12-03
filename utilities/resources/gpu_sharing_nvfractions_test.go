// Copyright 2025 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"

	"github.com/kai-scheduler/api/constants"
	schedulingv1alpha2 "github.com/kai-scheduler/api/scheduling/v1alpha2"
)

func TestCalcGpuFractionAnnotationForContainer(t *testing.T) {
	got := CalcGpuFractionAnnotationForContainer("main")
	want := constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix
	if got != want {
		t.Fatalf("CalcGpuFractionAnnotationForContainer() = %q, want %q", got, want)
	}
}

func TestGpuMemoryAnnotationToNvFractionsMemoryRequest(t *testing.T) {
	got := GpuMemoryAnnotationToNvFractionsMemoryRequest(2048)
	want := resource.MustParse("2Gi")
	if got.Cmp(want) != 0 {
		t.Fatalf("GpuMemoryAnnotationToNvFractionsMemoryRequest() = %s, want %s", got.String(), want.String())
	}
}

func TestExtractNvFractionsData(t *testing.T) {
	tests := []struct {
		name              string
		annotations       map[string]string
		want              map[string]NvFractionsContainerRequest
		wantErrContaining string
	}{
		{
			name: "extracts request and limit by container",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "1Gi",
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryLimitSuffix:   "2Gi",
				"other-annotation": "ignored",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request: quantityPtr("1Gi"),
					Limit:   quantityPtr("2Gi"),
				},
			},
		},
		{
			name: "extracts request and limit by container - ignore visible devices annotation",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix:  "1Gi",
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryLimitSuffix:    "2Gi",
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsVisibleDevicesSuffix: "1,2",
				"other-annotation": "ignored",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request: quantityPtr("1Gi"),
					Limit:   quantityPtr("2Gi"),
				},
			},
		},
		{
			name: "defaults request from limit",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryLimitSuffix: "2Gi",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request: quantityPtr("2Gi"),
					Limit:   quantityPtr("2Gi"),
				},
			},
		},
		{
			name: "extracts multiple containers",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix:    "1Gi",
				constants.NvFractionsAnnotationPrefix + "sidecar" + constants.NvFractionsMemoryRequestSuffix: "512Mi",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request: quantityPtr("1Gi"),
				},
				"sidecar": {
					Request: quantityPtr("512Mi"),
				},
			},
		},
		{
			name: "compute sharing mode annotation does not break extraction of a sibling container's request",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"):                                   "sm-sharing",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request:     quantityPtr("1Gi"),
					ComputeMode: ptr.To(schedulingv1alpha2.GPUComputeSharingModeSMSharing),
				},
			},
		},
		{
			name: "skips device list annotation",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "1Gi",
				CalcGpuVisibleDevicesAnnotationForContainer("main"):                                       "gpu-0",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request: quantityPtr("1Gi"),
				},
			},
		},
		{
			name: "extracts a min-guaranteed compute share",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"): "1Gi",
				minGuaranteedKey("main"):                      "0.2",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request: quantityPtr("1Gi"),
					Compute: &GPUComputeShare{Policy: GPUComputePolicyMinGuaranteed, MilliShare: 200},
				},
			},
		},
		{
			name: "extracts a fixed compute share with its mode",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"):           "1Gi",
				CalcGpuComputeSharingModeAnnotationForContainer("main"): "sm-sharing",
				fixedKey("main"): "0.3",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {
					Request:     quantityPtr("1Gi"),
					ComputeMode: ptr.To(schedulingv1alpha2.GPUComputeSharingModeSMSharing),
					Compute:     &GPUComputeShare{Policy: GPUComputePolicyFixed, MilliShare: 300},
				},
			},
		},
		{
			name: "extracts a compute share on a container with no memory request",
			annotations: map[string]string{
				minGuaranteedKey("main"): "0.2",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {Compute: &GPUComputeShare{Policy: GPUComputePolicyMinGuaranteed, MilliShare: 200}},
			},
		},
		{
			name: "extracts compute shares on two containers",
			annotations: map[string]string{
				minGuaranteedKey("main"):  "0.2",
				minGuaranteedKey("other"): "0.4",
			},
			want: map[string]NvFractionsContainerRequest{
				"main":  {Compute: &GPUComputeShare{Policy: GPUComputePolicyMinGuaranteed, MilliShare: 200}},
				"other": {Compute: &GPUComputeShare{Policy: GPUComputePolicyMinGuaranteed, MilliShare: 400}},
			},
		},
		{
			name: "skips the applied annotation",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"): "1Gi",
				computeAppliedKey("main"):                     "0.375",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {Request: quantityPtr("1Gi")},
			},
		},
		{
			name: "never parses the applied annotation value",
			annotations: map[string]string{
				CalcGpuFractionAnnotationForContainer("main"): "1Gi",
				computeAppliedKey("main"):                     "abc",
			},
			want: map[string]NvFractionsContainerRequest{
				"main": {Request: quantityPtr("1Gi")},
			},
		},
		{
			name: "rejects an invalid compute share",
			annotations: map[string]string{
				minGuaranteedKey("main"): "1.5",
			},
			wantErrContaining: "gpu-compute.min-guaranteed must be a decimal in (0, 1)",
		},
		{
			name: "rejects an invalid min-guaranteed even when fixed wins",
			annotations: map[string]string{
				fixedKey("main"):         "0.3",
				minGuaranteedKey("main"): "abc",
			},
			wantErrContaining: "gpu-compute.min-guaranteed must be a decimal in (0, 1)",
		},
		{
			name: "rejects invalid annotation key",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main.unknown": "1Gi",
			},
			wantErrContaining: "invalid NvFractions annotation key",
		},
		{
			name: "rejects invalid quantity",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "bad",
			},
			wantErrContaining: "annotation value must be a valid Kubernetes memory quantity greater than 0",
		},
		{
			name: "rejects zero quantity",
			annotations: map[string]string{
				constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "0Mi",
			},
			wantErrContaining: "annotation value must be a valid Kubernetes memory quantity greater than 0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExtractNvFractionsData(podWithAnnotations(tt.annotations))
			assertErrorContains(t, err, tt.wantErrContaining)
			if tt.wantErrContaining != "" {
				return
			}
			assertNvFractionsData(t, got, tt.want)
		})
	}
}

func TestParseNvFractionsAnnotationKey(t *testing.T) {
	tests := []struct {
		name              string
		annotationKey     string
		wantContainerName string
		wantType          nvFractionsAnnotationType
		wantErrContaining string
	}{
		{
			name:              "request annotation",
			annotationKey:     constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix,
			wantContainerName: "main",
			wantType:          nvFractionsRequestAnnotation,
		},
		{
			name:              "limit annotation",
			annotationKey:     constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryLimitSuffix,
			wantContainerName: "main",
			wantType:          nvFractionsLimitAnnotation,
		},
		{
			name:              "visible devices annotation",
			annotationKey:     constants.NvFractionsAnnotationPrefix + "main2" + constants.NvFractionsVisibleDevicesSuffix,
			wantContainerName: "main2",
			wantType:          nvFractionsDevicesAnnotation,
		},
		{
			name:              "compute sharing mode annotation",
			annotationKey:     constants.NvFractionsAnnotationPrefix + "main" + constants.GpuComputeSharingModeSuffix,
			wantContainerName: "main",
			wantType:          nvFractionsComputeModeAnnotation,
		},
		{
			name:              "min-guaranteed compute annotation",
			annotationKey:     minGuaranteedKey("main"),
			wantContainerName: "main",
			wantType:          nvFractionsComputeMinGuaranteedAnnotation,
		},
		{
			name:              "fixed compute annotation",
			annotationKey:     fixedKey("main"),
			wantContainerName: "main",
			wantType:          nvFractionsComputeFixedAnnotation,
		},
		{
			name:              "applied compute annotation",
			annotationKey:     computeAppliedKey("main"),
			wantContainerName: "main",
			wantType:          nvFractionsComputeAppliedAnnotation,
		},
		{
			name:              "compute annotation with an empty container name",
			annotationKey:     fixedKey(""),
			wantErrContaining: "invalid NvFractions annotation key",
		},
		{
			name:              "max-allowed from an earlier design draft is not a key",
			annotationKey:     constants.NvFractionsAnnotationPrefix + "main.gpu-compute.max-allowed",
			wantErrContaining: "invalid NvFractions annotation key",
		},
		{
			name:              "unknown gpu-compute suffix",
			annotationKey:     constants.NvFractionsAnnotationPrefix + "main.gpu-compute.limit",
			wantErrContaining: "invalid NvFractions annotation key",
		},
		{
			name:              "invalid annotation",
			annotationKey:     constants.NvFractionsAnnotationPrefix + "main",
			wantErrContaining: "invalid NvFractions annotation key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			containerName, annotationType, err := parseNvFractionsAnnotationKey(tt.annotationKey)
			assertErrorContains(t, err, tt.wantErrContaining)
			if tt.wantErrContaining != "" {
				return
			}
			if containerName != tt.wantContainerName {
				t.Errorf("containerName = %q, want %q", containerName, tt.wantContainerName)
			}
			if annotationType != tt.wantType {
				t.Errorf("annotationType = %v, want %v", annotationType, tt.wantType)
			}
		})
	}
}

func assertNvFractionsData(
	t *testing.T, got map[string]NvFractionsContainerRequest, want map[string]NvFractionsContainerRequest,
) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("ExtractNvFractionsData() returned %d containers, want %d: %#v", len(got), len(want), got)
	}
	for containerName, wantData := range want {
		gotData, ok := got[containerName]
		if !ok {
			t.Fatalf("ExtractNvFractionsData() missing container %q in %#v", containerName, got)
		}
		assertQuantityString(t, gotData.Request, quantityString(wantData.Request))
		assertQuantityString(t, gotData.Limit, quantityString(wantData.Limit))
		if !reflect.DeepEqual(gotData.Compute, wantData.Compute) {
			t.Fatalf("Compute = %+v, want %+v", gotData.Compute, wantData.Compute)
		}
		if gotData.ComputeMode == nil && wantData.ComputeMode == nil {
			continue
		}
		if gotData.ComputeMode == nil || wantData.ComputeMode == nil || *gotData.ComputeMode != *wantData.ComputeMode {
			t.Fatalf("ComputeMode = %v, want %v", gotData.ComputeMode, wantData.ComputeMode)
		}
	}
}

func quantityPtr(value string) *resource.Quantity {
	quantity := resource.MustParse(value)
	return &quantity
}

func quantityString(quantity *resource.Quantity) string {
	if quantity == nil {
		return ""
	}
	return quantity.String()
}

// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package v2alpha2

import (
	"context"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kai-scheduler/api/constants"
)

func validReservation() *Reservation {
	return &Reservation{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-1", Namespace: "team-a"},
		Spec: ReservationSpec{
			PodGroupRef: &PodGroupSubGroupRef{Name: "dev-1-hold"},
			Consumers: ReservationConsumers{
				PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev-1"}},
			},
			Template: v1.PodTemplateSpec{
				Spec: v1.PodSpec{Containers: []v1.Container{{
					Name: "main",
					Resources: v1.ResourceRequirements{Requests: v1.ResourceList{
						constants.NvidiaGpuResource: resource.MustParse("8"),
					}},
				}}},
			},
		},
	}
}

func TestReservationValidateCreate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Reservation)
		wantErr string
	}{
		{
			name:   "valid hold",
			mutate: func(*Reservation) {},
		},
		{
			name: "valid plan with an empty selector",
			mutate: func(r *Reservation) {
				r.Spec.Mode = ReservationModePlan
				r.Spec.Consumers.PodSelector = metav1.LabelSelector{}
			},
		},
		{
			name:   "zero ttl disables expiry",
			mutate: func(r *Reservation) { r.Spec.TTL = &metav1.Duration{} },
		},
		{
			name:    "negative ttl",
			mutate:  func(r *Reservation) { r.Spec.TTL = &metav1.Duration{Duration: -time.Minute} },
			wantErr: "ttl must not be negative",
		},
		{
			name: "invalid selector",
			mutate: func(r *Reservation) {
				r.Spec.Consumers.PodSelector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "app", Operator: "Near"}}
			},
			wantErr: "consumers.podSelector",
		},
		{
			name:    "no containers",
			mutate:  func(r *Reservation) { r.Spec.Template.Spec.Containers = nil },
			wantErr: "at least one container is required",
		},
		{
			name:    "no requests",
			mutate:  func(r *Reservation) { r.Spec.Template.Spec.Containers[0].Resources = v1.ResourceRequirements{} },
			wantErr: "must request a non-zero resource",
		},
		{
			name: "only zero requests",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources = v1.ResourceRequirements{Requests: v1.ResourceList{
					v1.ResourceCPU: resource.MustParse("0"),
				}}
			},
			wantErr: "must request a non-zero resource",
		},
		{
			name: "limits only default the requests",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources = v1.ResourceRequirements{Limits: v1.ResourceList{
					constants.NvidiaGpuResource: resource.MustParse("8"),
				}}
			},
		},
		{
			name: "overhead alone counts",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources = v1.ResourceRequirements{}
				r.Spec.Template.Spec.Overhead = v1.ResourceList{v1.ResourceMemory: resource.MustParse("1Gi")}
			},
		},
		{
			name:    "missing podGroupRef",
			mutate:  func(r *Reservation) { r.Spec.PodGroupRef = nil },
			wantErr: "podGroupRef is required",
		},
		{
			name: "fractional extended resource",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources.Requests[constants.NvidiaGpuResource] = resource.MustParse("500m")
			},
			wantErr: "must be a whole number",
		},
		{
			name: "extended resource request differs from limit",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources.Limits = v1.ResourceList{
					constants.NvidiaGpuResource: resource.MustParse("4"),
				}
			},
			wantErr: "must equal its limit",
		},
		{
			name: "cpu request below its limit is fine",
			mutate: func(r *Reservation) {
				c := &r.Spec.Template.Spec.Containers[0]
				c.Resources.Requests[v1.ResourceCPU] = resource.MustParse("500m")
				c.Resources.Limits = v1.ResourceList{v1.ResourceCPU: resource.MustParse("2")}
			},
		},
		{
			name: "init container is checked",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.InitContainers = []v1.Container{{
					Name: "init",
					Resources: v1.ResourceRequirements{Requests: v1.ResourceList{
						constants.NvidiaGpuResource: resource.MustParse("1500m"),
					}},
				}}
			},
			wantErr: "container init",
		},
		{
			name: "mig resource",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources.Requests = v1.ResourceList{
					v1.ResourceName(constants.NvidiaMigResourcePrefix + "1g.10gb"): resource.MustParse("1"),
				}
			},
			wantErr: "partial-GPU",
		},
		{
			name: "gpu memory resource",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources.Requests = v1.ResourceList{
					constants.NvidiaGpuMemory: resource.MustParse("4000"),
				}
			},
			wantErr: "partial-GPU",
		},
		{
			name: "per-container fraction annotation",
			mutate: func(r *Reservation) {
				r.Spec.Template.Annotations = map[string]string{
					constants.NvFractionsAnnotationPrefix + "main" + constants.NvFractionsMemoryRequestSuffix: "4000",
				}
			},
			wantErr: "fractional GPU",
		},
		{
			name: "gpu fraction limit shorthand",
			mutate: func(r *Reservation) {
				r.Spec.Template.Annotations = map[string]string{constants.GpuFractionLimit: "0.5"}
			},
			wantErr: "fractional GPU",
		},
		{
			name: "gpu memory limit shorthand",
			mutate: func(r *Reservation) {
				r.Spec.Template.Annotations = map[string]string{constants.GpuMemoryLimit: "2000"}
			},
			wantErr: "fractional GPU",
		},
		{
			name:    "gpu fraction",
			mutate:  func(r *Reservation) { r.Spec.Template.Annotations = map[string]string{constants.GpuFraction: "0.5"} },
			wantErr: "fractional GPU",
		},
		{
			name:    "gpu memory",
			mutate:  func(r *Reservation) { r.Spec.Template.Annotations = map[string]string{constants.GpuMemory: "2000"} },
			wantErr: "fractional GPU",
		},
		{
			name: "pod resource claim",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.ResourceClaims = []v1.PodResourceClaim{{Name: "gpu"}}
			},
			wantErr: "template.spec.resourceClaims",
		},
		{
			name: "container resource claim",
			mutate: func(r *Reservation) {
				r.Spec.Template.Spec.Containers[0].Resources.Claims = []v1.ResourceClaim{{Name: "gpu"}}
			},
			wantErr: "container main",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reservation := validReservation()
			tt.mutate(reservation)

			_, err := (&Reservation{}).ValidateCreate(context.Background(), reservation)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

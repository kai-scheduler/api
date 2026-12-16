// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package v2alpha2

import (
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// ReservationMode says whether the scheduler holds the capacity it finds or only reports it.
// +kubebuilder:validation:Enum=Hold;Plan
type ReservationMode string

const (
	// ReservationModeHold holds the placed capacity until a consumer takes it or the TTL passes.
	ReservationModeHold ReservationMode = "Hold"
	// ReservationModePlan evaluates the placement once and reports it, holding nothing.
	ReservationModePlan ReservationMode = "Plan"
)

// ReservationSharing says how many pods may take a hold.
// +kubebuilder:validation:Enum=Single
type ReservationSharing string

const (
	// ReservationSharingSingle lets one pod take the whole hold.
	ReservationSharingSingle ReservationSharing = "Single"
)

// ReservationState is the lifecycle state of a Reservation.
type ReservationState string

const (
	// ReservationStatePending has no placement yet.
	ReservationStatePending ReservationState = "Pending"
	// ReservationStateReserved holds capacity on status.placement.nodeName.
	ReservationStateReserved ReservationState = "Reserved"
	// ReservationStateConsumed was taken by the pod in status.podRefs. Terminal.
	ReservationStateConsumed ReservationState = "Consumed"
	// ReservationStateExpired passed its TTL unconsumed. Terminal.
	ReservationStateExpired ReservationState = "Expired"
	// ReservationStateFits is a Plan reservation the scheduler could place on
	// status.placement.nodeName. Terminal; nothing is held.
	ReservationStateFits ReservationState = "Fits"
	// ReservationStateUnschedulable is a Plan reservation the scheduler could not place. Terminal.
	ReservationStateUnschedulable ReservationState = "Unschedulable"
)

// ReservationSpec defines a slot of node capacity for a pod that does not exist yet.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type ReservationSpec struct {
	// PodGroupRef names the holder PodGroup in the same namespace, and optionally its SubGroup.
	// Queue, priority, preemptibility, gang rules and topology come from the holder.
	// Admission requires it until holders can be created on a Reservation's behalf.
	// +optional
	PodGroupRef *PodGroupSubGroupRef `json:"podGroupRef,omitempty"`

	// Consumers selects the pods that may take the hold.
	Consumers ReservationConsumers `json:"consumers"`

	// Mode is Hold or Plan. Every Reservation of one holder must use the same mode.
	// +kubebuilder:default=Hold
	// +optional
	Mode ReservationMode `json:"mode,omitempty"`

	// Sharing is Single: one pod takes the whole hold.
	// +kubebuilder:default=Single
	// +optional
	Sharing ReservationSharing `json:"sharing,omitempty"`

	// Template describes the slot as a pod. Only scheduling fields are honored: resources,
	// overhead, nodeSelector, affinity, tolerations, labels and annotations. A consumer takes
	// the hold when its effective request vector equals the template's.
	Template v1.PodTemplateSpec `json:"template"`

	// TTL bounds the Reservation's life from creation. Zero disables it.
	// +kubebuilder:default="24h"
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('0s')",message="ttl must be a non-negative duration"
	// +optional
	TTL *metav1.Duration `json:"ttl,omitempty"`
}

// PodGroupSubGroupRef names a PodGroup and optionally one of its SubGroups.
type PodGroupSubGroupRef struct {
	// Name is the PodGroup's name.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// SubGroup is the SubGroup's name. Empty means the PodGroup's default SubGroup.
	// +optional
	SubGroup string `json:"subGroup,omitempty"`
}

// ReservationConsumers says which pods may take a hold.
type ReservationConsumers struct {
	// PodSelector selects eligible pods among those in the Reservation's namespace whose PodGroup
	// shares the holder's queue, priority class and preemptibility. An empty selector matches all of them.
	PodSelector metav1.LabelSelector `json:"podSelector"`
}

// ReservationStatus is written by the scheduler only.
type ReservationStatus struct {
	// Conditions report object-wide problems, such as a missing holder PodGroup.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Placement is where the capacity is held, or for a Plan reservation where it fits.
	// +optional
	Placement *ReservationPlacement `json:"placement,omitempty"`

	// State is the Reservation's lifecycle state.
	// +optional
	State ReservationState `json:"state,omitempty"`

	// Reason is a machine-readable explanation of State.
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message is a human-readable explanation of State.
	// +optional
	Message string `json:"message,omitempty"`

	// LastTransitionTime is when State last changed.
	// +optional
	LastTransitionTime *metav1.Time `json:"lastTransitionTime,omitempty"`

	// PodRefs records the pod that took the hold.
	// +listType=map
	// +listMapKey=uid
	// +optional
	PodRefs []ReservationPodRef `json:"podRefs,omitempty"`
}

// ReservationPlacement is a node a Reservation is placed on.
type ReservationPlacement struct {
	// NodeName is the node's name.
	NodeName string `json:"nodeName"`
}

// ReservationPodRef identifies a pod that took a hold.
type ReservationPodRef struct {
	// Name is the pod's name.
	Name string `json:"name"`
	// UID is the pod's UID.
	UID types.UID `json:"uid"`
}

// +genclient
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=rsv
// +kubebuilder:printcolumn:name="Mode",type=string,JSONPath=`.spec.mode`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Node",type=string,JSONPath=`.status.placement.nodeName`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Reservation is a slot of node capacity for a pod of another PodGroup that does not exist yet.
type Reservation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ReservationSpec   `json:"spec"`
	Status ReservationStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ReservationList contains a list of Reservation.
type ReservationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Reservation `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Reservation{}, &ReservationList{})
}

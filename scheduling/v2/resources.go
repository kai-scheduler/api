// Copyright 2025 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package v2

// QueueResources holds the resource settings of a queue, one entry per resource type.
type QueueResources struct {
	// GPU resources in fractions. 0.7 = 70% of a gpu
	GPU QueueResource `json:"gpu,omitempty"`

	// CPU resources in millicpus. 1000 = 1 cpu
	CPU QueueResource `json:"cpu,omitempty"`

	// Memory resources in megabytes. 1 = 10^6  (1000*1000) bytes
	Memory QueueResource `json:"memory,omitempty"`
}

// QueueResource holds the settings of a queue for one resource type. Quota and Limit use the unit of that
// resource: GPUs (fractions allowed) for gpu, millicpus for cpu, megabytes (10^6 bytes) for memory.
type QueueResource struct {
	// Quota is the amount of the resource guaranteed to the queue: GPUs for gpu, millicpus for cpu, megabytes for
	// memory. -1 means unlimited. When not set or 0, nothing is guaranteed and the queue can get this resource
	// only as over-quota.
	// +optional
	Quota float64 `json:"quota"`

	// OverQuotaWeight is the weight of the queue when resources left after quotas are met are divided among
	// sibling queues of the same priority. It has no unit: the share of a queue is proportional to its weight.
	// When not set or 0, the queue gets no over-quota share.
	// +optional
	OverQuotaWeight float64 `json:"overQuotaWeight"`

	// Limit is the most of the resource the queue can use, quota included, in the same unit as quota. -1 means
	// no limit. When not set or 0, the queue cannot use this resource at all, so set -1 for a resource that
	// should not be capped.
	// +optional
	Limit float64 `json:"limit"`
}

/*
 * SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
 * SPDX-License-Identifier: Apache-2.0
 */

package source

import (
	"fmt"

	openapi "github.com/dsx-ai-factory/run-ai/control-plane/workloads/pkg/client/generated"
	"github.com/dsx-ai-factory/run-ai/control-plane/workloads/pkg/database/models"
	karta "github.com/run-ai/karta/pkg/api/runai/v1alpha1"
	"k8s.io/utils/ptr"
)

const (
	llmisvcRootComponent   = "llminferenceservice"
	llmisvcCategory        = "Deploy"
	llmisvcPriority        = "very-high"
	llmisvcConditionsPath  = ".status.conditions"
	llmisvcConditionType   = "type"
	llmisvcConditionStatus = "status"
	llmisvcReadyCondition  = "Ready"
	llmisvcServicePodGroup = "service"
	llmisvcLWSPodGroup     = "group"
	llmisvcAppsGroup       = "apps"
	llmisvcDeploymentKind  = "Deployment"
	llmisvcLWSGroup        = "leaderworkerset.x-k8s.io"
	llmisvcLWSKind         = "LeaderWorkerSet"
)

func GetKserveLLMInferenceServiceRIConfiguration() KartaConfiguration {
	return KartaConfiguration{
		Category:       llmisvcCategory,
		Priority:       llmisvcPriority,
		Preemptibility: openapi.WORKLOADTYPEPREEMPTIBILITY_NON_PREEMPTIBLE,
		Kartas: []models.Karta{
			BuildKServeLLMInferenceServiceV1alpha1(),
			BuildKServeLLMInferenceServiceV1alpha2(),
		},
	}
}

// BuildKServeLLMInferenceServiceV1alpha1 returns the built-in Karta for LLMInferenceService
// v1alpha1. Every field and condition it reads is identical to v1alpha2 (the storage version
// and conversion hub), so it is registered to accept manifests still written for v1alpha1.
func BuildKServeLLMInferenceServiceV1alpha1() models.Karta {
	return buildKServeLLMInferenceService("v1alpha1")
}

// BuildKServeLLMInferenceServiceV1alpha2 returns the built-in Karta for LLMInferenceService
// v1alpha2.
//
// Keep in sync: workloads-manager tests read a JSON copy of this Karta from
// control-plane/workloads-manager/pkg/services/testdata/ownership/krt-v1alpha2-serving-kserve-io-llminferenceservice.json
// (pod ownership stamping and the Workloads V2 dryRun tests). It is not generated
// automatically: after changing this definition, regenerate it by JSON-marshalling
// karta.Karta(BuildKServeLLMInferenceServiceV1alpha2()) with apiVersion run.ai/v1alpha1 and
// kind Karta, then dropping metadata, status and null fields.
func BuildKServeLLMInferenceServiceV1alpha2() models.Karta {
	return buildKServeLLMInferenceService("v1alpha2")
}

// Status expression fragments. Failed and Initializing share them so they never both match.
const (
	llmisvcNotReady = `([.status.conditions[]? | select(.type == "Ready" and .status == "True")] | length == 0)`
	llmisvcStopped  = `([.status.conditions[]? | select(.reason == "Stopped")] | length > 0)`
	// A preset merge failure, or a reason that needs a spec or cluster fix. Transient
	// Reconcile*Error reasons are left out. ProgressDeadlineExceeded is not listed: KServe
	// copies the Deployment's Available condition last, which overwrites the Progressing reason.
	llmisvcFailedCondition = `([.status.conditions[]? | select(.status == "False" and (
		(.type == "PresetsCombined" and .reason != "Stopped")
		or (.reason as $r | [
			"RefsInvalid",
			"InvalidHTTPRoute",
			"InvalidPVCEvictorConfiguration",
			"UnsupportedSchedulerPlugin",
			"UnsafeKVEventsZMQEndpoint",
			"ScalingCRDNotFound"
		] | any(. == $r))
	))] | length > 0)`
	// Pods rolling out or routing waiting on its Gateway. A crash-looping Deployment also
	// reports MinimumReplicasUnavailable; KServe gives no separate signal for it.
	llmisvcProgressingCondition = `([.status.conditions[]? | select(.status == "False" and (.reason as $r | [
		"MinimumReplicasUnavailable",
		"Progressing",
		"WaitingForGateway"
	] | any(. == $r)))] | length > 0)`
)

func buildKServeLLMInferenceService(version string) models.Karta {
	const expressionTrue = "true"

	// Ready=False alone cannot mean Failed: KServe also reports it while Deployments roll out
	// (MinimumReplicasUnavailable) and when the service is stopped (reason Stopped).
	failedExpression := llmisvcNotReady + " and " + llmisvcFailedCondition
	initializingExpression := llmisvcNotReady + " and (" + llmisvcStopped + " | not) and (" +
		llmisvcFailedCondition + " | not) and " + llmisvcProgressingCondition

	childComponents := append(
		llmisvcWorkloadComponents("workload", ".spec", "llminferenceservice-workload"),
		llmisvcWorkloadComponents("prefill", ".spec.prefill", "llminferenceservice-workload-prefill")...,
	)
	childComponents = append(childComponents, llmisvcComponent(
		"scheduler", llmisvcDeploymentGVK, `(.spec.router.scheduler | select(. != null))`, "template",
		"llminferenceservice-router-scheduler",
		karta.ScaleDefinition{ReplicasPath: ptr.To(`(.spec.router.scheduler | select(. != null)) | .replicas`)},
	))
	// TODO: model the standalone tokenizer Deployment (spec.router.scheduler.tokenizer).
	// KServe labels its pods app.kubernetes.io/component=tokenizer, which is not specific to
	// KServe, so a selector on that label alone could claim unrelated pods. It needs a
	// combined match, e.g. also app.kubernetes.io/part-of=llminferenceservice.

	return models.Karta{
		Spec: karta.KartaSpec{
			StructureDefinition: karta.StructureDefinition{
				RootComponent: karta.ComponentDefinition{
					Name: llmisvcRootComponent,
					Kind: &karta.GroupVersionKind{
						Group:   "serving.kserve.io",
						Version: version,
						Kind:    "LLMInferenceService",
					},
					// Ref: https://kserve.github.io/website/docs/model-serving/generative-inference/llmisvc/llmisvc-status
					StatusDefinition: &karta.StatusDefinition{
						ConditionsDefinition: &karta.ConditionsDefinition{
							Path:             llmisvcConditionsPath,
							TypeFieldName:    llmisvcConditionType,
							StatusFieldName:  llmisvcConditionStatus,
							MessageFieldName: ptr.To("message"),
						},
						StatusMappings: karta.StatusMappings{
							Initializing: []karta.StatusMatcher{
								{
									ByExpression: &karta.ExpressionMatcher{
										Expression:     initializingExpression,
										ExpectedResult: expressionTrue,
									},
								},
							},
							Running: []karta.StatusMatcher{
								{
									// Ready aggregates PresetsCombined, WorkloadsReady and RouterReady.
									ByConditions: []karta.ExpectedCondition{
										{Type: llmisvcReadyCondition, Status: ptr.To("True")},
									},
								},
							},
							Failed: []karta.StatusMatcher{
								{
									ByExpression: &karta.ExpressionMatcher{
										Expression:     failedExpression,
										ExpectedResult: expressionTrue,
									},
								},
							},
						},
					},
				},
				ChildComponents: childComponents,
			},
			Instructions: karta.OptimizationInstructions{
				GangScheduling: &karta.GangSchedulingInstruction{
					PodGroups: []karta.PodGroupDefinition{
						{
							// Same choice as InferenceService, which gangs all predictor and
							// transformer pods of a service: all single-node decode and prefill
							// pods of one LLMInferenceService are placed together.
							Name: llmisvcServicePodGroup,
							Members: []karta.PodGroupMemberDefinition{
								llmisvcServiceGroupMember("workload"),
								llmisvcServiceGroupMember("prefill"),
							},
						},
						{
							// Each LeaderWorkerSet group (decode or prefill) must be placed as a unit.
							Name: llmisvcLWSPodGroup,
							Members: []karta.PodGroupMemberDefinition{
								llmisvcLWSGroupMember("workload-leader"),
								llmisvcLWSGroupMember("workload-worker"),
								llmisvcLWSGroupMember("prefill-leader"),
								llmisvcLWSGroupMember("prefill-worker"),
							},
						},
					},
				},
			},
		},
	}
}

// llmisvcWorkloadComponents models one WorkloadSpec (the top-level decode workload or
// spec.prefill). KServe renders it as a Deployment when worker is unset, otherwise as a
// LeaderWorkerSet whose leader runs template and whose workers run worker. Pods are told
// apart by the app.kubernetes.io/component label KServe sets on each.
//
// Child components of the LLMInferenceService Karta (scheduler is added by the caller):
//
//	Component        Kind             Pod spec from                    app.kubernetes.io/component
//	---------------  ---------------  -------------------------------  ---------------------------------------------
//	workload         Deployment       .spec.template                   llminferenceservice-workload
//	workload-leader  LeaderWorkerSet  .spec.template                   llminferenceservice-workload-leader
//	workload-worker  LeaderWorkerSet  .spec.worker                     llminferenceservice-workload-worker
//	prefill          Deployment       .spec.prefill.template           llminferenceservice-workload-prefill
//	prefill-leader   LeaderWorkerSet  .spec.prefill.template           llminferenceservice-workload-leader-prefill
//	prefill-worker   LeaderWorkerSet  .spec.prefill.worker             llminferenceservice-workload-worker-prefill
//	scheduler        Deployment       .spec.router.scheduler.template  llminferenceservice-router-scheduler
//
// Only the Deployment or the LeaderWorkerSet variant of a workload exists at a time; the
// inactive variant has no instances (see llmisvcComponent).
//
// TODO: resolve LLMInferenceServiceConfig references. KServe merges the service with the
// configs in spec.baseRefs; that result picks the topology (worker, prefill, prefill.worker,
// router.scheduler, parallelism) and with it the default presets that supply the pod templates.
// This Karta reads only the LLMInferenceService object, so:
//   - Topology guards (InstanceIdPath and every path): a worker, prefill or scheduler that comes
//     only from a baseRef is missed. Its pods match no active component, and they receive
//     neither write-back (e.g. schedulerName) nor ownership labels.
//   - Scale: replicas, parallelism (LeaderWorkerSet group size), scaling bounds and
//     router.scheduler.replicas fall back to defaults when set only in a config.
//   - Pod spec reads: containers (so GPU requests), schedulerName, priorityClassName, affinity,
//     resourceClaims, labels and annotations show only what the object itself sets.
//
// Not affected: status (written by KServe), pod selectors and gang keys (labels on the real
// pods), and writes, because KServe applies the service last, so values written here win.
func llmisvcWorkloadComponents(name, specPath, componentLabel string) []karta.ComponentDefinition {
	singleNode := fmt.Sprintf("(%s | select(. != null and .worker == null))", specPath)
	multiNode := fmt.Sprintf("(%s | select(. != null and .worker != null))", specPath)
	// Mirrors ParallelismSpec.GetSize: data/dataLocal when data parallel, else pipeline.
	const groupSize = `((.parallelism // {}) as $p
		| if (($p.data // 0) > 0 or ($p.dataLocal // 0) > 0)
			then ([((([($p.data // 1), 1] | max) / ([($p.dataLocal // 1), 1] | max)) | floor), 1] | max)
		elif (($p.pipeline // 0) > 0) then $p.pipeline
		else 1 end)`

	return []karta.ComponentDefinition{
		llmisvcComponent(name, llmisvcDeploymentGVK, singleNode, "template", componentLabel, karta.ScaleDefinition{
			ReplicasPath:    ptr.To(singleNode + " | (.replicas // 1)"),
			MinReplicasPath: ptr.To(singleNode + " | .scaling.minReplicas"),
			MaxReplicasPath: ptr.To(singleNode + " | .scaling.maxReplicas"),
		}),
		llmisvcComponent(name+"-leader", llmisvcLWSGVK, multiNode, "template", componentLabel+"-leader", karta.ScaleDefinition{
			ReplicasPath: ptr.To(multiNode + " | (.replicas // 1)"),
		}),
		llmisvcComponent(name+"-worker", llmisvcLWSGVK, multiNode, "worker", componentLabel+"-worker", karta.ScaleDefinition{
			ReplicasPath: ptr.To(multiNode + " | ((.replicas // 1) * (" + groupSize + " - 1))"),
		}),
	}
}

var (
	llmisvcDeploymentGVK = &karta.GroupVersionKind{Group: llmisvcAppsGroup, Version: "v1", Kind: llmisvcDeploymentKind}
	llmisvcLWSGVK        = &karta.GroupVersionKind{Group: llmisvcLWSGroup, Version: "v1", Kind: llmisvcLWSKind}
)

// llmisvcComponent builds a component whose every path starts at active, a jq expression
// that yields the owning spec object (WorkloadSpec or SchedulerSpec) only while the
// component exists and nothing otherwise.
//
// KServe picks the topology from field presence (worker, prefill, router.scheduler), so an
// inactive component must select nothing. Karta otherwise extracts an empty instance for it,
// and code that writes every instance back (dromos setting schedulerName, for one) would
// create the field and switch the service to multi-node, P/D or a managed scheduler.
// InstanceIdPath yields one id while active and none otherwise; scale paths start at the
// same expression so their result count always matches.
//
// The fragmented form keeps labels and annotations on the spec object next to the pod
// spec, so pod ownership stamping anchors on that object and still works when the pod
// spec itself comes from a preset.
func llmisvcComponent(name string, kind *karta.GroupVersionKind, active, podField, componentLabel string, scale karta.ScaleDefinition) karta.ComponentDefinition {
	pod := active + "." + podField
	return karta.ComponentDefinition{
		Name:           name,
		Kind:           kind,
		OwnerRef:       ptr.To(llmisvcRootComponent),
		InstanceIdPath: ptr.To(fmt.Sprintf("%s | %q", active, name)),
		SpecDefinition: &karta.SpecDefinition{
			FragmentedPodSpecDefinition: &karta.FragmentedPodSpecDefinition{
				LabelsPath:            ptr.To(active + ".labels"),
				AnnotationsPath:       ptr.To(active + ".annotations"),
				ContainersPath:        ptr.To(pod + ".containers"),
				SchedulerNamePath:     ptr.To(pod + ".schedulerName"),
				PriorityClassNamePath: ptr.To(pod + ".priorityClassName"),
				NodeAffinityPath:      ptr.To(pod + ".affinity.nodeAffinity"),
				PodAffinityPath:       ptr.To(pod + ".affinity.podAffinity"),
				ResourceClaimsPath:    ptr.To(pod + ".resourceClaims"),
			},
		},
		ScaleDefinition: &scale,
		PodSelector: &karta.PodSelector{
			ComponentTypeSelector: &karta.ComponentTypeSelector{
				KeyPath: `.metadata.labels["app.kubernetes.io/component"]`,
				Value:   ptr.To(componentLabel),
			},
			// Pods are matched to the component by label; the single instance id is constant.
			ComponentInstanceSelector: &karta.ComponentInstanceSelector{IdPath: fmt.Sprintf("%q", name)},
		},
	}
}

// The component selector already limits members to KServe workload pods, so the generic
// app.kubernetes.io/name label is enough to identify the owning service.
func llmisvcServiceGroupMember(componentName string) karta.PodGroupMemberDefinition {
	return karta.PodGroupMemberDefinition{
		ComponentName: componentName,
		GroupByKeyPaths: []string{
			`.metadata.labels["app.kubernetes.io/name"]`,
		},
	}
}

func llmisvcLWSGroupMember(componentName string) karta.PodGroupMemberDefinition {
	return karta.PodGroupMemberDefinition{
		ComponentName: componentName,
		GroupByKeyPaths: []string{
			`.metadata.labels["leaderworkerset.sigs.k8s.io/name"]`,
			`.metadata.labels["leaderworkerset.sigs.k8s.io/group-index"] // "0"`,
		},
	}
}

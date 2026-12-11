// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package containerdlogprocessor

import (
	"testing"
)

func TestIsContainerdLog(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		expected bool
	}{
		{
			name:     "Valid containerd log",
			body:     `time="2025-12-20T03:15:21.415044815Z" level=error msg="ttrpc: received message on inactive stream" stream=2591`,
			expected: true,
		},
		{
			name:     "Valid info log",
			body:     `time="2025-12-20T00:36:52.452501259Z" level=info msg="shim disconnected" id=1111111111111111111111111111111111111111111111111111111111111111 namespace=moby`,
			expected: true,
		},
		{
			name:     "Not containerd log",
			body:     "some random log message",
			expected: false,
		},
		{
			name:     "Empty message",
			body:     "",
			expected: false,
		},
		{
			name:     "JSON log",
			body:     `{"level":"info","msg":"hello"}`,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsContainerdLog(tt.body)
			if result != tt.expected {
				t.Errorf("IsContainerdLog(%q) = %v, want %v", tt.body, result, tt.expected)
			}
		})
	}
}

func TestParseContainerdLog(t *testing.T) {
	tests := []struct {
		name              string
		body              string
		expectedLevel     string
		expectedMessage   string
		expectedContainer string
		expectedNamespace string
		expectedEventType string
		expectedImage     string
		expectedError     string
		expectedCleanMsg  string
	}{
		{
			name:             "ttrpc inactive stream error",
			body:             `time="2025-12-20T03:15:21.415044815Z" level=error msg="ttrpc: received message on inactive stream" stream=2591`,
			expectedLevel:    "error",
			expectedMessage:  "ttrpc: received message on inactive stream",
			expectedCleanMsg: "containerd: ttrpc inactive stream 2591",
		},
		{
			name:              "shim disconnected",
			body:              `time="2025-12-20T00:36:52.452501259Z" level=info msg="shim disconnected" id=1111111111111111111111111111111111111111111111111111111111111111 namespace=moby`,
			expectedLevel:     "info",
			expectedMessage:   "shim disconnected",
			expectedContainer: "1111111111111111111111111111111111111111111111111111111111111111", // pragma: allowlist secret
			expectedNamespace: "moby",
			expectedCleanMsg:  "containerd: shim disconnect 111111111111",
		},
		{
			name:              "container event discarded - deleted",
			body:              `time="2026-01-02T04:18:04.077043798Z" level=info msg="container event discarded" container=2222222222222222222222222222222222222222222222222222222222222222 type=CONTAINER_DELETED_EVENT`,
			expectedLevel:     "info",
			expectedMessage:   "container event discarded",
			expectedContainer: "2222222222222222222222222222222222222222222222222222222222222222", // pragma: allowlist secret
			expectedEventType: "CONTAINER_DELETED_EVENT",
			expectedCleanMsg:  "containerd: container deleted 222222222222",
		},
		{
			name:              "container event discarded - stopped",
			body:              `time="2026-01-02T04:17:37.966197690Z" level=info msg="container event discarded" container=3333333333333333333333333333333333333333333333333333333333333333 type=CONTAINER_STOPPED_EVENT`,
			expectedLevel:     "info",
			expectedMessage:   "container event discarded",
			expectedContainer: "3333333333333333333333333333333333333333333333333333333333333333", // pragma: allowlist secret
			expectedEventType: "CONTAINER_STOPPED_EVENT",
			expectedCleanMsg:  "containerd: container stopped 333333333333",
		},
		{
			name:             "PullImage",
			body:             `time="2026-01-02T04:12:40.985824409Z" level=info msg="PullImage \"123456789012.dkr.ecr.us-east-1.amazonaws.com/otelcol-gateway:v0.1.53\""`,
			expectedLevel:    "info",
			expectedMessage:  `PullImage "123456789012.dkr.ecr.us-east-1.amazonaws.com/otelcol-gateway:v0.1.53"`,
			expectedImage:    "123456789012.dkr.ecr.us-east-1.amazonaws.com/otelcol-gateway:v0.1.53",
			expectedCleanMsg: "containerd: pulling 123456789012.dkr.ecr.us-east-1.amazonaws.com/otelcol-gateway:v0.1.53",
		},
		{
			name:              "StopPodSandbox",
			body:              `time="2026-01-02T04:13:04.033593647Z" level=info msg="StopPodSandbox for \"2222222222222222222222222222222222222222222222222222222222222222\""`,
			expectedLevel:     "info",
			expectedMessage:   `StopPodSandbox for "2222222222222222222222222222222222222222222222222222222222222222"`, // pragma: allowlist secret
			expectedContainer: "2222222222222222222222222222222222222222222222222222222222222222",                      // pragma: allowlist secret
			expectedCleanMsg:  "containerd: stopping sandbox 222222222222",
		},
		{
			name:             "context deadline exceeded",
			body:             `time="2025-12-20T03:14:24.429611058Z" level=error msg="post event" error="context deadline exceeded"`,
			expectedLevel:    "error",
			expectedMessage:  "post event",
			expectedError:    "context deadline exceeded",
			expectedCleanMsg: "containerd: post event failed: context deadline exceeded",
		},
		{
			name:             "forward event error",
			body:             `time="2025-12-20T03:14:23.977892841Z" level=error msg="forward event" error="context deadline exceeded"`,
			expectedLevel:    "error",
			expectedMessage:  "forward event",
			expectedError:    "context deadline exceeded",
			expectedCleanMsg: "containerd: forward event failed: context deadline exceeded",
		},
		{
			name:             "warning unknown status",
			body:             `time="2025-12-20T03:13:14.783376669Z" level=warning msg="unknown status" status=0`,
			expectedLevel:    "warning",
			expectedMessage:  "unknown status",
			expectedCleanMsg: "containerd: unknown status 0",
		},
		{
			name:              "connecting to shim",
			body:              `time="2025-12-20T00:41:42.524282418Z" level=info msg="connecting to shim 4444444444444444444444444444444444444444444444444444444444444444" address="unix:///run/containerd/s/5555555555555555555555555555555555555555555555555555555555555555" namespace=moby protocol=ttrpc version=3`,
			expectedLevel:     "info",
			expectedMessage:   "connecting to shim 4444444444444444444444444444444444444444444444444444444444444444",
			expectedNamespace: "moby",
			expectedCleanMsg:  "containerd: shim connect 444444444444",
		},
		{
			name:              "RemoveContainer",
			body:              `time="2025-12-20T00:00:52.501220351Z" level=info msg="RemoveContainer for \"6666666666666666666666666666666666666666666666666666666666666666\""`,
			expectedLevel:     "info",
			expectedMessage:   `RemoveContainer for "6666666666666666666666666666666666666666666666666666666666666666"`, // pragma: allowlist secret
			expectedContainer: "6666666666666666666666666666666666666666666666666666666666666666",                       // pragma: allowlist secret
			expectedCleanMsg:  "containerd: removing container 666666666666",
		},
		{
			name:              "get state error",
			body:              `time="2025-12-20T03:13:14.782287509Z" level=error msg="get state for 7777777777777777777777777777777777777777777777777777777777777777" error="context deadline exceeded"`,
			expectedLevel:     "error",
			expectedMessage:   "get state for 7777777777777777777777777777777777777777777777777777777777777777",
			expectedContainer: "7777777777777777777777777777777777777777777777777777777777777777", // pragma: allowlist secret
			expectedError:     "context deadline exceeded",
			expectedCleanMsg:  "containerd: get state 777777777777 failed: context deadline exceeded",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseContainerdLog(tt.body)

			if result == nil {
				t.Fatalf("ParseContainerdLog(%q) = nil, want non-nil", tt.body)
			}

			if result.Level != tt.expectedLevel {
				t.Errorf("Level = %q, want %q", result.Level, tt.expectedLevel)
			}
			if result.Message != tt.expectedMessage {
				t.Errorf("Message = %q, want %q", result.Message, tt.expectedMessage)
			}
			if tt.expectedContainer != "" && result.ContainerID != tt.expectedContainer {
				t.Errorf("ContainerID = %q, want %q", result.ContainerID, tt.expectedContainer)
			}
			if tt.expectedNamespace != "" && result.Namespace != tt.expectedNamespace {
				t.Errorf("Namespace = %q, want %q", result.Namespace, tt.expectedNamespace)
			}
			if tt.expectedEventType != "" && result.EventType != tt.expectedEventType {
				t.Errorf("EventType = %q, want %q", result.EventType, tt.expectedEventType)
			}
			if tt.expectedImage != "" && result.Image != tt.expectedImage {
				t.Errorf("Image = %q, want %q", result.Image, tt.expectedImage)
			}
			if tt.expectedError != "" && result.Error != tt.expectedError {
				t.Errorf("Error = %q, want %q", result.Error, tt.expectedError)
			}
			if tt.expectedCleanMsg != "" && result.CleanMsg != tt.expectedCleanMsg {
				t.Errorf("CleanMsg = %q, want %q", result.CleanMsg, tt.expectedCleanMsg)
			}
		})
	}
}

func TestShortID(t *testing.T) {
	tests := []struct {
		id       string
		expected string
	}{
		{"1111111111111111111111111111111111111111111111111111111111111111", "111111111111"}, // pragma: allowlist secret
		{"short", "short"},
		{"123456789012", "123456789012"},  // pragma: allowlist secret
		{"1234567890123", "123456789012"}, // pragma: allowlist secret
	}

	for _, tt := range tests {
		result := shortID(tt.id)
		if result != tt.expected {
			t.Errorf("shortID(%q) = %q, want %q", tt.id, result, tt.expected)
		}
	}
}

func TestIsContainerID(t *testing.T) {
	tests := []struct {
		id       string
		expected bool
	}{
		{"1111111111111111111111111111111111111111111111111111111111111111", true}, // pragma: allowlist secret
		{"abcdef123456", true}, // pragma: allowlist secret
		{"short", false},
		{"not-hex-value", false},
		{"ABCDEF123456", false}, // pragma: allowlist secret (uppercase variant)
	}

	for _, tt := range tests {
		result := isContainerID(tt.id)
		if result != tt.expected {
			t.Errorf("isContainerID(%q) = %v, want %v", tt.id, result, tt.expected)
		}
	}
}

func TestParsePodSandboxMetadata(t *testing.T) {
	tests := []struct {
		name                 string
		body                 string
		expectedPodName      string
		expectedPodUID       string
		expectedPodNamespace string
		expectedPodAttempt   string
		expectedCleanMsg     string
	}{
		{
			name:                 "RunPodSandbox with PodSandboxMetadata",
			body:                 `time="2026-01-02T04:36:01.085444170Z" level=info msg="RunPodSandbox for &PodSandboxMetadata{Name:otel-hub-0,Uid:00000000-1111-4222-8333-444444444444,Namespace:opentelemetry,Attempt:0,}"`,
			expectedPodName:      "otel-hub-0",
			expectedPodUID:       "00000000-1111-4222-8333-444444444444",
			expectedPodNamespace: "opentelemetry",
			expectedPodAttempt:   "0",
			expectedCleanMsg:     "containerd: sandbox otel-hub-0 (opentelemetry)",
		},
		{
			name:                 "RunPodSandbox returns sandbox id",
			body:                 `time="2026-01-02T04:36:01.143798046Z" level=info msg="RunPodSandbox for &PodSandboxMetadata{Name:otel-hub-0,Uid:00000000-1111-4222-8333-444444444444,Namespace:opentelemetry,Attempt:0,} returns sandbox id \"0123456789ab0123456789ab0123456789ab0123456789ab0123456789ab0123\""`,
			expectedPodName:      "otel-hub-0",
			expectedPodUID:       "00000000-1111-4222-8333-444444444444",
			expectedPodNamespace: "opentelemetry",
			expectedPodAttempt:   "0",
			expectedCleanMsg:     "containerd: sandbox otel-hub-0 (opentelemetry) -> 0123456789ab",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseContainerdLog(tt.body)

			if result == nil {
				t.Fatalf("ParseContainerdLog(%q) = nil, want non-nil", tt.body)
			}

			if result.PodName != tt.expectedPodName {
				t.Errorf("PodName = %q, want %q", result.PodName, tt.expectedPodName)
			}
			if result.PodUID != tt.expectedPodUID {
				t.Errorf("PodUID = %q, want %q", result.PodUID, tt.expectedPodUID)
			}
			if result.PodNamespace != tt.expectedPodNamespace {
				t.Errorf("PodNamespace = %q, want %q", result.PodNamespace, tt.expectedPodNamespace)
			}
			if result.PodAttempt != tt.expectedPodAttempt {
				t.Errorf("PodAttempt = %q, want %q", result.PodAttempt, tt.expectedPodAttempt)
			}
			if tt.expectedCleanMsg != "" && result.CleanMsg != tt.expectedCleanMsg {
				t.Errorf("CleanMsg = %q, want %q", result.CleanMsg, tt.expectedCleanMsg)
			}
		})
	}
}

func TestParseContainerMetadata(t *testing.T) {
	tests := []struct {
		name                     string
		body                     string
		expectedContainerName    string
		expectedContainerAttempt string
		expectedCleanMsg         string
	}{
		{
			name:                     "CreateContainer with ContainerMetadata",
			body:                     `time="2026-01-02T04:36:01.298477797Z" level=info msg="CreateContainer within sandbox \"0123456789ab0123456789ab0123456789ab0123456789ab0123456789ab0123\" for &ContainerMetadata{Name:otel-hub,Attempt:0,}"`,
			expectedContainerName:    "otel-hub",
			expectedContainerAttempt: "0",
			expectedCleanMsg:         "containerd: create otel-hub (0123456789ab)",
		},
		{
			name:                     "CreateContainer with both Pod and Container metadata",
			body:                     `time="2026-01-02T04:36:01.298477797Z" level=info msg="CreateContainer within sandbox \"0123456789ab0123456789ab0123456789ab0123456789ab0123456789ab0123\" for container &ContainerMetadata{Name:init-fs,Attempt:0,} within &PodSandboxMetadata{Name:otel-hub-0,Uid:00000000-1111-4222-8333-444444444444,Namespace:opentelemetry,Attempt:0,}"`,
			expectedContainerName:    "init-fs",
			expectedContainerAttempt: "0",
			expectedCleanMsg:         "containerd: create init-fs in otel-hub-0 (0123456789ab)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseContainerdLog(tt.body)

			if result == nil {
				t.Fatalf("ParseContainerdLog(%q) = nil, want non-nil", tt.body)
			}

			if result.ContainerName != tt.expectedContainerName {
				t.Errorf("ContainerName = %q, want %q", result.ContainerName, tt.expectedContainerName)
			}
			if result.ContainerAttempt != tt.expectedContainerAttempt {
				t.Errorf("ContainerAttempt = %q, want %q", result.ContainerAttempt, tt.expectedContainerAttempt)
			}
			if tt.expectedCleanMsg != "" && result.CleanMsg != tt.expectedCleanMsg {
				t.Errorf("CleanMsg = %q, want %q", result.CleanMsg, tt.expectedCleanMsg)
			}
		})
	}
}

func TestStartContainer(t *testing.T) {
	body := `time="2026-01-02T04:36:01.500000000Z" level=info msg="StartContainer for \"0123456789ab0123456789ab0123456789ab0123456789ab0123456789ab0123\""`
	result := ParseContainerdLog(body)

	if result == nil {
		t.Fatalf("ParseContainerdLog(%q) = nil, want non-nil", body)
	}

	if result.ContainerID != "0123456789ab0123456789ab0123456789ab0123456789ab0123456789ab0123" { // pragma: allowlist secret
		t.Errorf("ContainerID = %q, want %q", result.ContainerID, "0123456789ab0123456789ab0123456789ab0123456789ab0123456789ab0123") // pragma: allowlist secret
	}

	expectedCleanMsg := "containerd: start 0123456789ab"
	if result.CleanMsg != expectedCleanMsg {
		t.Errorf("CleanMsg = %q, want %q", result.CleanMsg, expectedCleanMsg)
	}
}

func TestPulledImage(t *testing.T) {
	body := `time="2026-01-02T04:36:04.100000000Z" level=info msg="Pulled image \"123456789012.dkr.ecr.us-east-1.amazonaws.com/otelcol-gateway:v0.1.53\" with image id \"sha256:abc123\", repo tag \"v0.1.53\", repo digest \"sha256:def456\", size 50000000 in 3.5s"`
	result := ParseContainerdLog(body)

	if result == nil {
		t.Fatalf("ParseContainerdLog(%q) = nil, want non-nil", body)
	}

	expectedImage := "123456789012.dkr.ecr.us-east-1.amazonaws.com/otelcol-gateway:v0.1.53"
	if result.Image != expectedImage {
		t.Errorf("Image = %q, want %q", result.Image, expectedImage)
	}

	expectedCleanMsg := "containerd: pulled 123456789012.dkr.ecr.us-east-1.amazonaws.com/otelcol-gateway:v0.1.53"
	if result.CleanMsg != expectedCleanMsg {
		t.Errorf("CleanMsg = %q, want %q", result.CleanMsg, expectedCleanMsg)
	}
}

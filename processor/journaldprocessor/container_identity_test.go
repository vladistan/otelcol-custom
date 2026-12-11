// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package journaldprocessor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

const (
	idShort = "00000000a001"
	idFull  = "00000000a0010000000000000000000000000000000000000000000000000000"
	idFullB = "00000000b0020000000000000000000000000000000000000000000000000000"
	image   = "registry.example.com/team/example-app:1.2.3"
	cgroup  = "/system.slice/docker.service"
)

func containerConfig() *Config {
	cfg := defaultConfig()
	cfg.ContainerIdentity = true
	return cfg
}

func containerExtendedConfig() *Config {
	cfg := containerConfig()
	cfg.MapExtended = true
	return cfg
}

// dockerBody is the journal entry of a Docker container, as the journald log driver writes it.
func dockerBody(extra map[string]any) map[string]any {
	body := map[string]any{
		"MESSAGE": "GET /health 200", "PRIORITY": "6",
		"CONTAINER_ID": idShort, "CONTAINER_ID_FULL": idFull, "CONTAINER_NAME": "example-app",
		"CONTAINER_TAG": idShort, "IMAGE_NAME": image,
		"_COMM": "dockerd", "_HOSTNAME": "host-a.example.com", "_PID": "900",
		"_SYSTEMD_UNIT": "docker.service", "_SYSTEMD_CGROUP": cgroup, "_TRANSPORT": "journal",
	}
	for k, v := range extra {
		if v == nil {
			delete(body, k)
			continue
		}
		body[k] = v
	}
	return body
}

// daemonBody is a Docker daemon line: no CONTAINER_* field.
func daemonBody() map[string]any {
	return map[string]any{
		"MESSAGE": "daemon ready", "PRIORITY": "6", "_COMM": "dockerd", "_HOSTNAME": "host-a.example.com",
		"_PID": "900", "_SYSTEMD_UNIT": "docker.service", "_SYSTEMD_CGROUP": cgroup, "_TRANSPORT": "journal",
	}
}

func wantAttr(t *testing.T, m pcommon.Map, key, want string) {
	t.Helper()
	got, ok := attrOf(t, m, key)
	if !ok {
		t.Errorf("attribute %q missing, want %q", key, want)
		return
	}
	if got != want {
		t.Errorf("%s = %q, want %q", key, got, want)
	}
}

func wantNoAttr(t *testing.T, m pcommon.Map, key string) {
	t.Helper()
	if v, ok := m.Get(key); ok {
		t.Errorf("attribute %q = %q, want it absent", key, v.AsString())
	}
}

func TestContainerIdentity_ConfigIsOffByDefaultAndNeedsSetResource(t *testing.T) {
	if defaultConfig().ContainerIdentity {
		t.Fatal("container_identity is on by default")
	}
	cfg := containerConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("container_identity with set_resource: %v", err)
	}
	cfg.SetResource = false
	cfg.SplitResources = false
	if err := cfg.Validate(); err == nil {
		t.Fatal("container_identity without set_resource validated")
	}
}

func TestContainerIdentity_ArraysBecomeStrings(t *testing.T) {
	cases := []struct {
		name     string
		extra    map[string]any
		wantBody string
		wantName string
	}{
		{"string_message_unchanged", nil, "GET /health 200", "example-app"},
		{"string_array_joined_with_newline", map[string]any{"MESSAGE": []any{"first line", "second line"}}, "first line\nsecond line", "example-app"},
		{"one_element_array_is_that_element", map[string]any{"CONTAINER_NAME": []any{"example-app"}}, "GET /health 200", "example-app"},
		{"name_array_joined", map[string]any{"CONTAINER_NAME": []any{"example-app", "example-app-2"}}, "GET /health 200", "example-app\nexample-app-2"},
		{"int_array_is_utf8_bytes", map[string]any{"MESSAGE": []any{int64(99), int64(97), int64(102), int64(195), int64(169)}}, "café", "example-app"},
		{"float_array_from_json_is_bytes", map[string]any{"MESSAGE": []any{float64(99), float64(97), float64(102), float64(195), float64(169)}}, "café", "example-app"},
		{"invalid_byte_becomes_replacement", map[string]any{"MESSAGE": []any{int64(97), int64(255), int64(98)}}, "a�b", "example-app"},
		{"empty_array_is_empty_string", map[string]any{"MESSAGE": []any{}}, "", "example-app"},
		{"mixed_array_joins_each_element", map[string]any{"MESSAGE": []any{"a", int64(7)}}, "a\n7", "example-app"},
		{"integer_out_of_byte_range_joins_as_text", map[string]any{"MESSAGE": []any{int64(300), int64(1)}}, "300\n1", "example-app"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ld, _ := oneRecord(t, dockerBody(tc.extra))

			res, lr := onlyRecord(t, run(t, containerConfig(), ld))

			if lr.Body().Type() != pcommon.ValueTypeStr || lr.Body().Str() != tc.wantBody {
				t.Errorf("body = %v %q, want string %q", lr.Body().Type(), lr.Body().AsString(), tc.wantBody)
			}
			wantAttr(t, res, "container.name", tc.wantName)
			wantAttr(t, res, "service.name", tc.wantName)
		})
	}
}

func TestContainerIdentity_ArrayInAnyContainerFieldBecomesAString(t *testing.T) {
	ld, _ := oneRecord(t, dockerBody(map[string]any{"CONTAINER_PARTIAL_MESSAGE": []any{"abc", "def"}}))

	_, lr := onlyRecord(t, run(t, containerConfig(), ld))

	fields, ok := mapAttr(t, lr.Attributes(), attrFields)
	if !ok {
		t.Fatal("journald.fields missing")
	}
	wantAttr(t, fields, "CONTAINER_PARTIAL_MESSAGE", "abc\ndef")
}

func TestContainerIdentity_OffLeavesAnArrayAsJSONText(t *testing.T) {
	ld, _ := oneRecord(t, dockerBody(map[string]any{"MESSAGE": []any{"first line", "second line"}}))

	_, lr := onlyRecord(t, run(t, defaultConfig(), ld))

	if got, want := lr.Body().AsString(), `["first line","second line"]`; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestContainerIdentity_ContainerRecordGetsTheContainerIdentity(t *testing.T) {
	ld, _ := oneRecord(t, dockerBody(nil))

	res, lr := onlyRecord(t, run(t, containerConfig(), ld))

	wantAttr(t, res, "container.id", idFull)
	wantAttr(t, res, "container.name", "example-app")
	wantAttr(t, res, "container.image.name", image)
	wantAttr(t, res, "service.name", "example-app")
	wantAttr(t, lr.Attributes(), "log.source", "docker")
}

func TestContainerIdentity_RecordWithoutContainerFieldsIsJournald(t *testing.T) {
	ld, _ := oneRecord(t, daemonBody())

	res, lr := onlyRecord(t, run(t, containerConfig(), ld))

	wantAttr(t, lr.Attributes(), "log.source", "journald")
	wantAttr(t, res, "service.name", "docker.service")
	for _, key := range []string{"container.id", "container.name", "container.image.name"} {
		wantNoAttr(t, res, key)
	}
}

func TestContainerIdentity_OffSetsNoContainerAttributesAndNoLogSource(t *testing.T) {
	ld, _ := oneRecord(t, dockerBody(nil))

	res, lr := onlyRecord(t, run(t, defaultConfig(), ld))

	for _, key := range []string{"container.id", "container.name", "container.image.name"} {
		wantNoAttr(t, res, key)
	}
	wantAttr(t, res, "service.name", "docker.service")
	wantNoAttr(t, lr.Attributes(), "log.source")
}

func TestContainerIdentity_PrecedenceOfTheResourceAttributes(t *testing.T) {
	cases := []struct {
		name   string
		preset map[string]any
		extra  map[string]any
		attr   string
		want   string
		absent bool
	}{
		{"preset_service_name_wins", map[string]any{"service.name": "edge-app"}, nil, "service.name", "edge-app", false},
		{"container_name_beats_unit", nil, nil, "service.name", "example-app", false},
		{"empty_container_name_falls_back_to_unit", nil, map[string]any{"CONTAINER_NAME": ""}, "service.name", "docker.service", false},
		{"empty_container_name_sets_no_container_name", nil, map[string]any{"CONTAINER_NAME": ""}, "container.name", "", true},
		{"preset_container_id_wins", map[string]any{"container.id": "preset-id"}, nil, "container.id", "preset-id", false},
		{"full_id_beats_the_short_id", nil, nil, "container.id", idFull, false},
		{"short_id_when_there_is_no_full_id", nil, map[string]any{"CONTAINER_ID_FULL": nil}, "container.id", idShort, false},
		{"full_id_alone_is_the_id", nil, map[string]any{"CONTAINER_ID": nil}, "container.id", idFull, false},
		{"empty_full_id_falls_back_to_the_short_id", nil, map[string]any{"CONTAINER_ID_FULL": ""}, "container.id", idShort, false},
		{"both_ids_empty_set_no_id", nil, map[string]any{"CONTAINER_ID_FULL": "", "CONTAINER_ID": ""}, "container.id", "", true},
		{"preset_container_name_wins", map[string]any{"container.name": "preset-name"}, nil, "container.name", "preset-name", false},
		{"image_name_field_is_the_image", nil, nil, "container.image.name", image, false},
		{"image_name_beats_a_custom_tag", nil, map[string]any{"CONTAINER_TAG": "custom-tag"}, "container.image.name", image, false},
		{"custom_tag_is_the_image_without_image_name", nil, map[string]any{"IMAGE_NAME": nil, "CONTAINER_TAG": "custom-tag"}, "container.image.name", "custom-tag", false},
		{"default_tag_equal_to_the_short_id_is_no_image", nil, map[string]any{"IMAGE_NAME": nil}, "container.image.name", "", true},
		{"default_tag_inside_the_full_id_is_no_image", nil, map[string]any{"IMAGE_NAME": nil, "CONTAINER_ID": nil, "CONTAINER_TAG": idShort}, "container.image.name", "", true},
		{"no_tag_no_image_sets_none", nil, map[string]any{"IMAGE_NAME": nil, "CONTAINER_TAG": nil}, "container.image.name", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ld := batchWith(t, tc.preset, dockerBody(tc.extra))

			res, _ := onlyRecord(t, run(t, containerConfig(), ld))

			if tc.absent {
				wantNoAttr(t, res, tc.attr)
				return
			}
			wantAttr(t, res, tc.attr, tc.want)
		})
	}
}

func TestContainerIdentity_ExtendedMappingMovesTransportAndCgroup(t *testing.T) {
	t.Run("container_record", func(t *testing.T) {
		ld, _ := oneRecord(t, dockerBody(nil))

		res, lr := onlyRecord(t, run(t, containerExtendedConfig(), ld))

		wantAttr(t, res, "container.id", idFull)
		wantAttr(t, lr.Attributes(), "systemd.cgroup", cgroup)
		wantAttr(t, lr.Attributes(), "log.source", "docker")
		wantAttr(t, lr.Attributes(), "journald.transport", "journal")
	})
	t.Run("record_without_container_fields", func(t *testing.T) {
		ld, _ := oneRecord(t, daemonBody())

		res, lr := onlyRecord(t, run(t, containerExtendedConfig(), ld))

		wantAttr(t, res, "container.id", cgroup)
		wantNoAttr(t, lr.Attributes(), "systemd.cgroup")
		wantAttr(t, lr.Attributes(), "log.source", "journald")
		wantAttr(t, lr.Attributes(), "journald.transport", "journal")
	})
	t.Run("option_off_keeps_the_transport_in_log_source", func(t *testing.T) {
		ld, _ := oneRecord(t, dockerBody(nil))

		res, lr := onlyRecord(t, run(t, extendedConfig(), ld))

		wantAttr(t, res, "container.id", cgroup)
		wantAttr(t, lr.Attributes(), "log.source", "journal")
		wantNoAttr(t, lr.Attributes(), "journald.transport")
		wantNoAttr(t, lr.Attributes(), "systemd.cgroup")
	})
	t.Run("without_map_extended_the_transport_stays_in_keep_fields", func(t *testing.T) {
		ld, _ := oneRecord(t, dockerBody(nil))

		_, lr := onlyRecord(t, run(t, containerConfig(), ld))

		wantNoAttr(t, lr.Attributes(), "journald.transport")
		fields, _ := mapAttr(t, lr.Attributes(), attrFields)
		wantAttr(t, fields, "_TRANSPORT", "journal")
	})
}

func TestContainerIdentity_EachContainerGetsItsOwnResource(t *testing.T) {
	worker := dockerBody(map[string]any{
		"CONTAINER_ID": "00000000b002", "CONTAINER_ID_FULL": idFullB, "CONTAINER_NAME": "example-worker", "IMAGE_NAME": nil, "CONTAINER_TAG": "worker-tag",
	})
	ld := batchWith(t, map[string]any{}, dockerBody(nil), worker, dockerBody(map[string]any{"CONTAINER_NAME": []any{"example-app"}}), daemonBody())

	out := run(t, containerConfig(), ld)

	if got := out.ResourceLogs().Len(); got != 3 {
		t.Fatalf("got %d ResourceLogs, want 3 (app, worker, daemon)", got)
	}
	counts := map[string]int{}
	for i := 0; i < out.ResourceLogs().Len(); i++ {
		rl := out.ResourceLogs().At(i)
		name, _ := attrOf(t, rl.Resource().Attributes(), "service.name")
		counts[name] += rl.ScopeLogs().At(0).LogRecords().Len()
	}
	want := map[string]int{"example-app": 2, "example-worker": 1, "docker.service": 1}
	for name, n := range want {
		if counts[name] != n {
			t.Errorf("records for %s = %d, want %d", name, counts[name], n)
		}
	}
}

func TestContainerIdentity_MappedFieldsLeaveKeepFieldsAndTheOthersStay(t *testing.T) {
	ld, _ := oneRecord(t, dockerBody(map[string]any{"CONTAINER_PARTIAL_MESSAGE": "true"}))

	_, lr := onlyRecord(t, run(t, containerConfig(), ld))

	fields, ok := mapAttr(t, lr.Attributes(), attrFields)
	if !ok {
		t.Fatal("journald.fields missing")
	}
	for _, key := range []string{"CONTAINER_ID", "CONTAINER_ID_FULL", "CONTAINER_NAME", "CONTAINER_TAG", "IMAGE_NAME"} {
		if _, found := fields.Get(key); found {
			t.Errorf("%s is still in journald.fields", key)
		}
	}
	if _, found := fields.Get("CONTAINER_PARTIAL_MESSAGE"); !found {
		t.Error("CONTAINER_PARTIAL_MESSAGE is missing from journald.fields")
	}
}

func TestContainerIdentity_SkipWhenResourceHasStillGuardsServiceNameAndContainerID(t *testing.T) {
	cfg := containerExtendedConfig()
	cfg.SkipWhenResourceHas = []string{"container.name"}
	ld := batchWith(t, map[string]any{"container.name": "edge-name", "service.name": "edge-name"}, dockerBody(nil))

	res, lr := onlyRecord(t, run(t, cfg, ld))

	wantAttr(t, res, "service.name", "edge-name")
	wantAttr(t, res, "container.name", "edge-name")
	wantNoAttr(t, res, "container.id")
	wantAttr(t, lr.Attributes(), "log.source", "docker")
}

func TestContainerIdentity_NonMapBodyPassesUnchanged(t *testing.T) {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("plain text")

	out := run(t, containerConfig(), ld)

	_, lr := onlyRecord(t, out)
	if lr.Body().Str() != "plain text" {
		t.Errorf("body = %q, want it unchanged", lr.Body().Str())
	}
	wantNoAttr(t, lr.Attributes(), "log.source")
}

func TestContainerIdentity_FixturesAreMarkedInvented(t *testing.T) {
	raw, err := os.ReadFile("testdata/container_records.provenance.txt")
	if err != nil {
		t.Fatalf("read the provenance note: %v", err)
	}
	if !strings.HasPrefix(string(raw), "# provenance: invented\n") {
		t.Errorf("provenance note starts with %q, want the invented marker", strings.SplitN(string(raw), "\n", 2)[0])
	}
}

func TestExpectedOutput_ContainerIdentity(t *testing.T) {
	records := append(loadRecords(t, "records.json"), loadRecords(t, "container_records.json")...)
	got := map[string]json.RawMessage{}
	variants := map[string]*Config{"container": containerConfig(), "container_extended": containerExtendedConfig()}
	for name, cfg := range variants {
		got[name] = dumpLogs(t, run(t, cfg, batchOf(t, records)))
	}
	checkExpected(t, "expected_container_identity.json", got)
}

package protocol

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"google.golang.org/protobuf/reflect/protoreflect"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Explicit Go -> proto snake_case exceptions where naming avoids reserved keywords
// or includes unit suffixes.
var capsFieldNameExceptions = map[string]string{
	"Import":          "import_sessions",
	"WatchdogTimeout": "watchdog_timeout_ms",
}

// Proto AgentCaps fields owned by RuntimeEnv rather than individual adapters (Contract v4).
var runtimeEnvOwnedProtoFields = map[string]bool{
	"queue_after_turn": true,
	"withdraw_queued":  true,
	"clear_queue":      true,
	"queue_send_now":   true,
	"busy_default":     true,
}

func goFieldToProtoSnake(name string) string {
	if mapped, ok := capsFieldNameExceptions[name]; ok {
		return mapped
	}
	var b strings.Builder
	for i, r := range name {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func populateNonZero(v reflect.Value, idx int) {
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.String:
		v.SetString(string(runtime.WhenSteer))
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.String {
			v.Set(reflect.ValueOf([]string{"mode-a", "mode-b"}))
			return
		}
		panic("unsupported slice elem kind: " + v.Type().String())
	case reflect.Int64:
		if v.Type() == reflect.TypeFor[time.Duration]() {
			v.SetInt(int64(time.Duration(idx+1) * time.Second))
			return
		}
		panic("unsupported int64 type: " + v.Type().String())
	default:
		panic("unsupported Caps field type: " + v.Type().String())
	}
}

func TestCapsProtoFieldParity(t *testing.T) {
	goType := reflect.TypeFor[runtime.Caps]()
	protoFields := (&pb.AgentCaps{}).ProtoReflect().Descriptor().Fields()

	if goType.NumField()+len(runtimeEnvOwnedProtoFields) != protoFields.Len() {
		t.Fatalf("field count mismatch: runtime.Caps (%d) + runtimeEnvOwned (%d) != pb.AgentCaps (%d)",
			goType.NumField(), len(runtimeEnvOwnedProtoFields), protoFields.Len())
	}

	seenProto := map[string]bool{}
	for name := range runtimeEnvOwnedProtoFields {
		if protoFields.ByName(protoreflect.Name(name)) == nil {
			t.Errorf("runtimeEnvOwnedProtoFields names pb.AgentCaps.%s, which does not exist", name)
			continue
		}
		seenProto[name] = true
	}
	for i := range goType.NumField() {
		f := goType.Field(i)
		wantProto := goFieldToProtoSnake(f.Name)
		if runtimeEnvOwnedProtoFields[wantProto] {
			t.Errorf("runtime.Caps.%s maps to RuntimeEnv-owned field pb.AgentCaps.%s", f.Name, wantProto)
			continue
		}
		fd := protoFields.ByName(protoreflect.Name(wantProto))
		if fd == nil {
			t.Errorf("runtime.Caps.%s expects pb.AgentCaps.%s, which does not exist", f.Name, wantProto)
			continue
		}
		seenProto[wantProto] = true
	}
	for i := range protoFields.Len() {
		name := string(protoFields.Get(i).Name())
		if !seenProto[name] {
			t.Errorf("pb.AgentCaps.%s has no corresponding field in runtime.Caps or runtimeEnvOwnedProtoFields", name)
		}
	}

	// Populate every field in runtime.Caps and verify every adapter proto field becomes
	// non-zero while RuntimeEnv-owned fields remain unset in CapsToProto, and full
	// round-trip returns the exact input runtime.Caps.
	var full runtime.Caps
	fv := reflect.ValueOf(&full).Elem()
	for i := range fv.NumField() {
		populateNonZero(fv.Field(i), i)
	}

	p := CapsToProto(full)
	pm := p.ProtoReflect()
	for i := range protoFields.Len() {
		fd := protoFields.Get(i)
		name := string(fd.Name())
		if runtimeEnvOwnedProtoFields[name] {
			if pm.Has(fd) {
				t.Errorf("CapsToProto unexpectedly populated RuntimeEnv-owned field pb.AgentCaps.%s", name)
			}
			continue
		}
		if !pm.Has(fd) {
			t.Errorf("CapsToProto did not populate pb.AgentCaps.%s", name)
		}
	}
	back := CapsFromProto(p)
	if !reflect.DeepEqual(back, full) {
		t.Fatalf("full round-trip mismatch:\ngot:  %+v\nwant: %+v", back, full)
	}

	// RuntimeEnvCapsToProto populates ALL proto fields (including the 5 RuntimeEnv-owned
	// fields) and still round-trips adapter fields cleanly through CapsFromProto.
	pe := RuntimeEnvCapsToProto(full)
	pme := pe.ProtoReflect()
	for i := range protoFields.Len() {
		fd := protoFields.Get(i)
		if !pme.Has(fd) {
			t.Errorf("RuntimeEnvCapsToProto did not populate pb.AgentCaps.%s", fd.Name())
		}
	}
	if !pe.GetQueueAfterTurn() || !pe.GetWithdrawQueued() || !pe.GetClearQueue() || !pe.GetQueueSendNow() || pe.GetBusyDefault() != BusyDefaultAfterTurn {
		t.Fatalf("RuntimeEnvCapsToProto queue fields mismatch: %+v", pe)
	}
	if noSteer := RuntimeEnvCapsToProto(runtime.Caps{}); !noSteer.GetQueueAfterTurn() || !noSteer.GetWithdrawQueued() || !noSteer.GetClearQueue() || noSteer.GetQueueSendNow() || noSteer.GetBusyDefault() != BusyDefaultAfterTurn {
		t.Fatalf("RuntimeEnvCapsToProto(Steer=false) mismatch: %+v", noSteer)
	}
	if backEff := CapsFromProto(pe); !reflect.DeepEqual(backEff, full) {
		t.Fatalf("CapsFromProto(RuntimeEnvCapsToProto(full)) mismatch:\ngot:  %+v\nwant: %+v", backEff, full)
	}

	// Flip each field individually to catch swapped/copy-pasted mappings.
	for i := range goType.NumField() {
		var single runtime.Caps
		sv := reflect.ValueOf(&single).Elem()
		populateNonZero(sv.Field(i), i)

		pSingle := CapsToProto(single)
		pmSingle := pSingle.ProtoReflect()
		wantProto := goFieldToProtoSnake(goType.Field(i).Name)
		setCount := 0
		pmSingle.Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
			setCount++
			if string(fd.Name()) != wantProto {
				t.Errorf("setting runtime.Caps.%s unexpectedly set pb.AgentCaps.%s", goType.Field(i).Name, fd.Name())
			}
			return true
		})
		if setCount != 1 {
			t.Errorf("setting runtime.Caps.%s populated %d proto fields, want 1 (%s)", goType.Field(i).Name, setCount, wantProto)
		}

		gotSingle := CapsFromProto(pSingle)
		if !reflect.DeepEqual(gotSingle, single) {
			t.Errorf("single-field round-trip failed for runtime.Caps.%s:\ngot:  %+v\nwant: %+v", goType.Field(i).Name, gotSingle, single)
		}
	}
}

func TestCapsFromProtoNilAndSliceIsolation(t *testing.T) {
	if got := CapsFromProto(nil); !reflect.DeepEqual(got, runtime.Caps{}) {
		t.Fatalf("CapsFromProto(nil) = %+v, want zero", got)
	}
	orig := runtime.Caps{
		PermissionModes: []string{"default", "plan"},
		SandboxModes:    []string{"read-only", "workspace-write"},
	}
	p := CapsToProto(orig)
	p.PermissionModes[0] = "mutated"
	p.SandboxModes[0] = "mutated"
	if orig.PermissionModes[0] != "default" || orig.SandboxModes[0] != "read-only" {
		t.Fatalf("CapsToProto aliased input slices: %+v", orig)
	}

	back := CapsFromProto(p)
	back.PermissionModes[1] = "changed"
	if p.PermissionModes[1] != "plan" {
		t.Fatalf("CapsFromProto aliased proto slice: %v", p.PermissionModes)
	}
}

func TestCapsToActions(t *testing.T) {
	if got := CapsToActions(runtime.Caps{}); len(got) != 0 {
		t.Fatalf("zero Caps produced actions %v", got)
	}

	cases := []struct {
		name      string
		caps      runtime.Caps
		want      []string
		wantRTEnv []string
	}{
		{
			name: "claude_like",
			caps: runtime.Caps{
				Steer:              true,
				RewindConversation: true,
				RewindFiles:        true,
				StopSingleTask:     true,
			},
			want: []string{
				ActionRewind,
				ActionRewindCode,
				ActionStopBackground,
			},
			wantRTEnv: []string{
				ActionQueueSendNow,
				ActionQueueWithdraw,
				ActionRewind,
				ActionRewindCode,
				ActionStopBackground,
			},
		},
		{
			name: "no_steer_codex_like",
			caps: runtime.Caps{
				RewindConversation: true,
				StopAllTasks:       true,
			},
			want: []string{
				ActionRewind,
				ActionStopAllBackground,
			},
			wantRTEnv: []string{
				ActionQueueWithdraw,
				ActionRewind,
				ActionStopAllBackground,
			},
		},
		{
			name: "all",
			caps: runtime.Caps{
				Steer:              true,
				RewindConversation: true,
				RewindFiles:        true,
				StopSingleTask:     true,
				StopAllTasks:       true,
			},
			want: []string{
				ActionRewind,
				ActionRewindCode,
				ActionStopBackground,
				ActionStopAllBackground,
			},
			wantRTEnv: []string{
				ActionQueueSendNow,
				ActionQueueWithdraw,
				ActionRewind,
				ActionRewindCode,
				ActionStopBackground,
				ActionStopAllBackground,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CapsToActions(tc.caps); !slices.Equal(got, tc.want) {
				t.Fatalf("CapsToActions = %v, want %v", got, tc.want)
			}
			if got := RuntimeEnvCapsToActions(tc.caps); !slices.Equal(got, tc.wantRTEnv) {
				t.Fatalf("RuntimeEnvCapsToActions = %v, want %v", got, tc.wantRTEnv)
			}
		})
	}
}

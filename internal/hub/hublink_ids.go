package hub

import (
	"encoding/json"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// What a hublink token may reach, and how machine ids cross a link
// (docs/protocol.md §11.7).

// LinkScope is what a hublink token reaches on the hub that issued it:
// some of its own machines and environments. A chained hub's machines are
// never passed on.
type LinkScope struct {
	// Every machine of the hub, those paired later too.
	All bool `json:"all,omitempty"`
	// Machine ids ("m…": all of its environments) or "<machine id>/<env id>".
	Envs []string `json:"envs,omitempty"`
	// The link acts as a limited device: it may answer cards and send
	// messages, but not start sessions, take over terminals or forward
	// ports.
	Limited bool `json:"limited,omitempty"`
	// Relay-only (docs/spaces.md): CONNECT to this hub and a content-free
	// attention summary. No environments, sessions or items.
	Relay bool `json:"relay,omitempty"`
}

// ParseLinkScope reads a device's scope; an empty one reaches nothing.
func ParseLinkScope(s string) (LinkScope, error) {
	var sc LinkScope
	if s == "" {
		return sc, nil
	}
	err := json.Unmarshal([]byte(s), &sc)
	return sc, err
}

// String is the scope as the store keeps it.
func (s LinkScope) String() string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Role is the role the link has on this hub: owner, or limited.
func (s LinkScope) Role() pb.DeviceRole {
	if s.Limited {
		return pb.DeviceRole_DEVICE_ROLE_LIMITED
	}
	return pb.DeviceRole_DEVICE_ROLE_OWNER
}

// Machine reports whether the scope reaches any environment of a machine.
func (s LinkScope) Machine(id string) bool {
	if s.All {
		return true
	}
	return slices.ContainsFunc(s.Envs, func(e string) bool { return e == id || strings.HasPrefix(e, id+"/") })
}

// Env reports whether the scope reaches an environment.
func (s LinkScope) Env(machineID, envID string) bool {
	return s.All || slices.Contains(s.Envs, machineID) || slices.Contains(s.Envs, machineID+"/"+envID)
}

// chainedID is how a hub names a machine of a hub chained to it.
func chainedID(hubID, machineID string) string { return hubID + ":" + machineID }

// mapMachineIDs rewrites every machine_id field in a message and the
// messages it holds.
func mapMachineIDs(m protoreflect.Message, f func(string) string) {
	type set struct {
		fd protoreflect.FieldDescriptor
		v  string
	}
	var sets []set
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.Name() == "machine_id" && fd.Kind() == protoreflect.StringKind && fd.Cardinality() != protoreflect.Repeated:
			sets = append(sets, set{fd, f(v.String())})
		case fd.IsMap():
			if fd.MapValue().Message() != nil {
				v.Map().Range(func(_ protoreflect.MapKey, mv protoreflect.Value) bool {
					mapMachineIDs(mv.Message(), f)
					return true
				})
			}
		case fd.IsList():
			if fd.Message() != nil {
				l := v.List()
				for i := range l.Len() {
					mapMachineIDs(l.Get(i).Message(), f)
				}
			}
		case fd.Message() != nil:
			mapMachineIDs(v.Message(), f)
		}
		return true
	})
	for _, s := range sets {
		m.Set(s.fd, protoreflect.ValueOfString(s.v))
	}
}

// remapped is a copy of env with its machine ids rewritten.
func remapped(env *pb.Envelope, f func(string) string) *pb.Envelope {
	out := proto.Clone(env).(*pb.Envelope)
	mapMachineIDs(out.ProtoReflect(), f)
	return out
}

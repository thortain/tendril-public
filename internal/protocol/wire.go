package protocol

import (
	"context"
	"encoding/json"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// v0 uses a protobuf BytesValue containing strict typed JSON. This avoids an
// Android protoc/runtime dependency while keeping standard gRPC framing and TLS.
// Changing the envelope requires a protocol version change.
const StreamMethod = "/tendril.v0.Endpoint/Connect"
const EnrollMethod = "/tendril.v0.Endpoint/Enroll"

type Stream interface {
	SendMsg(any) error
	RecvMsg(any) error
	Context() context.Context
}

func Send(s Stream, m Message) error {
	m.Version = Version
	b, e := json.Marshal(m)
	if e != nil {
		return e
	}
	return s.SendMsg(wrapperspb.Bytes(b))
}
func Recv(s Stream) (Message, error) {
	var b wrapperspb.BytesValue
	var m Message
	e := s.RecvMsg(&b)
	if e == nil {
		e = json.Unmarshal(b.Value, &m)
	}
	return m, e
}
func Connect(ctx context.Context, c *grpc.ClientConn) (grpc.ClientStream, error) {
	return c.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, StreamMethod)
}
func Enroll(ctx context.Context, c *grpc.ClientConn, e Enrollment) (EnrollmentResult, error) {
	b, err := json.Marshal(e)
	if err != nil {
		return EnrollmentResult{}, err
	}
	var out wrapperspb.BytesValue
	err = c.Invoke(ctx, EnrollMethod, wrapperspb.Bytes(b), &out)
	var r EnrollmentResult
	if err == nil {
		err = json.Unmarshal(out.Value, &r)
	}
	return r, err
}

type EndpointServer interface {
	Connect(grpc.ServerStream) error
	Enroll(context.Context, Enrollment) (EnrollmentResult, error)
}

func Register(s *grpc.Server, h EndpointServer) {
	s.RegisterService(&grpc.ServiceDesc{ServiceName: "tendril.v0.Endpoint", HandlerType: (*EndpointServer)(nil), Streams: []grpc.StreamDesc{{StreamName: "Connect", ServerStreams: true, ClientStreams: true, Handler: func(x any, stream grpc.ServerStream) error { return x.(EndpointServer).Connect(stream) }}}, Methods: []grpc.MethodDesc{{MethodName: "Enroll", Handler: func(x any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
		var v wrapperspb.BytesValue
		if err := dec(&v); err != nil {
			return nil, err
		}
		var e Enrollment
		if err := json.Unmarshal(v.Value, &e); err != nil {
			return nil, err
		}
		r, err := x.(EndpointServer).Enroll(ctx, e)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(r)
		return wrapperspb.Bytes(b), err
	}}}}, h)
}

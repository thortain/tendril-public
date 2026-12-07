package protocol

// Management uses the existing private TLS listener, with a distinct identity
// and explicit controller grant. An enrolled endpoint is not an operator.
import (
	"context"
	"encoding/json"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const ManagementService = "tendril.v0.Management"
const ManagementMessageBytes = 3 << 20 // envelopes carry the existing 2 MiB API bodies
const ManagementBodyBytes = 2 << 20

type ManagementGrant struct {
	DeviceID                string `json:"device_id"`
	Route                   string `json:"route"`
	ExpectedPublicKeySHA256 string `json:"expected_public_key_sha256"`
	Enabled                 bool   `json:"enabled"`
}
type ManagementPairRequest struct {
	CSR []byte `json:"csr"`
}
type ManagementIdentity struct {
	ID          string `json:"id"`
	Certificate []byte `json:"certificate"`
}
type ManagementRequest struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   []byte `json:"body,omitempty"`
}
type ManagementResponse struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        []byte `json:"body"`
}
type ManagementServer interface {
	ManagementPair(context.Context, ManagementPairRequest) (ManagementIdentity, error)
	ManagementRenew(context.Context) (ManagementIdentity, error)
	ManagementCall(context.Context, ManagementRequest) (ManagementResponse, error)
}

func managementInvoke(ctx context.Context, c *grpc.ClientConn, method string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	var result wrapperspb.BytesValue
	if err = c.Invoke(ctx, "/"+ManagementService+"/"+method, wrapperspb.Bytes(b), &result,
		grpc.MaxCallRecvMsgSize(ManagementMessageBytes), grpc.MaxCallSendMsgSize(ManagementMessageBytes)); err != nil {
		return err
	}
	return json.Unmarshal(result.Value, out)
}
func PairManagement(ctx context.Context, c *grpc.ClientConn, in ManagementPairRequest) (out ManagementIdentity, err error) {
	err = managementInvoke(ctx, c, "Pair", in, &out)
	return
}
func RenewManagement(ctx context.Context, c *grpc.ClientConn) (out ManagementIdentity, err error) {
	err = managementInvoke(ctx, c, "Renew", struct{}{}, &out)
	return
}
func CallManagement(ctx context.Context, c *grpc.ClientConn, in ManagementRequest) (out ManagementResponse, err error) {
	err = managementInvoke(ctx, c, "Call", in, &out)
	return
}
func RegisterManagement(s *grpc.Server, h ManagementServer) {
	method := func(name string, call func(context.Context, []byte) (any, error)) grpc.MethodDesc {
		return grpc.MethodDesc{MethodName: name, Handler: func(_ any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			var v wrapperspb.BytesValue
			if err := dec(&v); err != nil {
				return nil, err
			}
			run := func(ctx context.Context, _ any) (any, error) {
				r, err := call(ctx, v.Value)
				if err != nil {
					return nil, err
				}
				b, err := json.Marshal(r)
				return wrapperspb.Bytes(b), err
			}
			if interceptor != nil {
				return interceptor(ctx, &v, &grpc.UnaryServerInfo{Server: h, FullMethod: "/" + ManagementService + "/" + name}, run)
			}
			return run(ctx, &v)
		}}
	}
	s.RegisterService(&grpc.ServiceDesc{ServiceName: ManagementService, HandlerType: (*ManagementServer)(nil), Methods: []grpc.MethodDesc{
		method("Pair", func(ctx context.Context, b []byte) (any, error) {
			var in ManagementPairRequest
			if err := json.Unmarshal(b, &in); err != nil {
				return nil, err
			}
			return h.ManagementPair(ctx, in)
		}),
		method("Renew", func(ctx context.Context, b []byte) (any, error) { return h.ManagementRenew(ctx) }),
		method("Call", func(ctx context.Context, b []byte) (any, error) {
			var in ManagementRequest
			if err := json.Unmarshal(b, &in); err != nil {
				return nil, err
			}
			return h.ManagementCall(ctx, in)
		}),
	}}, h)
}

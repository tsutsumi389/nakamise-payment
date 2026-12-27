// Package rpc は、APIの要求と返答を業務の言葉に置き換える。
package rpc

import (
	"context"
	"errors"
	"uuid"

	"connectrpc.com/connect"
	paymentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/payment/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
	"github.com/tsutsumi389/nakamise-payment/internal/usecase"
)

// Handler は PaymentService の実装。
type Handler struct {
	Authorize usecase.Authorize
	Operate   usecase.Operate
	Get       usecase.Get
	Movements usecase.Movements
}

func (h *Handler) AuthorizePayment(ctx context.Context, req *connect.Request[paymentv1.AuthorizePaymentRequest]) (*connect.Response[paymentv1.AuthorizePaymentResponse], error) {
	m := req.Msg
	p, err := h.Authorize.Do(ctx, usecase.AuthorizeInput{
		OrderID: m.GetOrderId(), Amount: m.GetAmountYen(), Token: m.GetPaymentMethodToken(), ReturnURL: m.GetReturnUrl(), Key: m.GetIdempotencyKey(),
	})
	if err != nil {
		return nil, toError(err)
	}
	return connect.NewResponse(&paymentv1.AuthorizePaymentResponse{Payment: toPayment(p, nil)}), nil
}

func (h *Handler) SyncPayment(ctx context.Context, req *connect.Request[paymentv1.SyncPaymentRequest]) (*connect.Response[paymentv1.SyncPaymentResponse], error) {
	p, err := operate(ctx, req.Msg.GetPaymentId(), h.Operate.Sync)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paymentv1.SyncPaymentResponse{Payment: p}), nil
}

func (h *Handler) CapturePayment(ctx context.Context, req *connect.Request[paymentv1.CapturePaymentRequest]) (*connect.Response[paymentv1.CapturePaymentResponse], error) {
	p, err := operate(ctx, req.Msg.GetPaymentId(), h.Operate.Capture)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paymentv1.CapturePaymentResponse{Payment: p}), nil
}

func (h *Handler) CancelPayment(ctx context.Context, req *connect.Request[paymentv1.CancelPaymentRequest]) (*connect.Response[paymentv1.CancelPaymentResponse], error) {
	p, err := operate(ctx, req.Msg.GetPaymentId(), h.Operate.Cancel)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paymentv1.CancelPaymentResponse{Payment: p}), nil
}

func (h *Handler) GetPayment(ctx context.Context, req *connect.Request[paymentv1.GetPaymentRequest]) (*connect.Response[paymentv1.GetPaymentResponse], error) {
	if err := requireID(req.Msg.GetPaymentId()); err != nil {
		return nil, err
	}
	p, refunds, err := h.Get.Do(ctx, req.Msg.GetPaymentId())
	if err != nil {
		return nil, toError(err)
	}
	return connect.NewResponse(&paymentv1.GetPaymentResponse{Payment: toPayment(p, refunds)}), nil
}

func (h *Handler) ListMovements(ctx context.Context, req *connect.Request[paymentv1.ListMovementsRequest]) (*connect.Response[paymentv1.ListMovementsResponse], error) {
	matches, err := h.Movements.Do(ctx, req.Msg.GetFrom().AsTime(), req.Msg.GetTo().AsTime())
	if err != nil {
		return nil, toError(err)
	}
	res := &paymentv1.ListMovementsResponse{}
	for _, m := range matches {
		res.Movements = append(res.Movements, &paymentv1.Movement{
			Kind: movementKinds[m.Kind], Id: m.ID, RecordedYen: m.Amount, ProviderYen: m.Provider, OccurredAt: timestamppb.New(m.At),
		})
	}
	return connect.NewResponse(res), nil
}

func operate(ctx context.Context, id string, do func(context.Context, string) (*domain.Payment, error)) (*paymentv1.Payment, error) {
	if err := requireID(id); err != nil {
		return nil, err
	}
	p, err := do(ctx, id)
	if err != nil {
		return nil, toError(err)
	}
	return toPayment(p, nil), nil
}

func requireID(id string) error {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("IDの形式が正しくありません"))
	}
	return nil
}

// toError は業務のエラーをAPIのエラーに変える。それ以外はそのまま返し、server が中身を隠す。
func toError(err error) error {
	for code, targets := range map[connect.Code][]error{
		connect.CodeInvalidArgument:    {domain.ErrInvalidOrder, domain.ErrInvalidAmount, usecase.ErrInvalidKey, usecase.ErrInvalidToken, usecase.ErrInvalidPeriod},
		connect.CodeFailedPrecondition: {domain.ErrNotCapturable},
		connect.CodeAlreadyExists:      {domain.ErrKeyReused},
		connect.CodeNotFound:           {domain.ErrPaymentNotFound},
		connect.CodeUnavailable:        {domain.ErrUnavailable},
	} {
		for _, target := range targets {
			if errors.Is(err, target) {
				return connect.NewError(code, target)
			}
		}
	}
	return err
}

var statuses = map[domain.Status]paymentv1.PaymentStatus{
	domain.StatusProcessing:     paymentv1.PaymentStatus_PAYMENT_STATUS_PROCESSING,
	domain.StatusRequiresAction: paymentv1.PaymentStatus_PAYMENT_STATUS_REQUIRES_ACTION,
	domain.StatusAuthorized:     paymentv1.PaymentStatus_PAYMENT_STATUS_AUTHORIZED,
	domain.StatusCaptured:       paymentv1.PaymentStatus_PAYMENT_STATUS_CAPTURED,
	domain.StatusCanceled:       paymentv1.PaymentStatus_PAYMENT_STATUS_CANCELED,
	domain.StatusFailed:         paymentv1.PaymentStatus_PAYMENT_STATUS_FAILED,
}

var reasons = map[domain.FailureReason]paymentv1.PaymentFailureReason{
	domain.ReasonDeclined:             paymentv1.PaymentFailureReason_PAYMENT_FAILURE_REASON_DECLINED,
	domain.ReasonAuthenticationFailed: paymentv1.PaymentFailureReason_PAYMENT_FAILURE_REASON_AUTHENTICATION_FAILED,
	domain.ReasonExpired:              paymentv1.PaymentFailureReason_PAYMENT_FAILURE_REASON_EXPIRED,
}

var refundStatuses = map[domain.RefundStatus]paymentv1.RefundStatus{
	domain.RefundPending:   paymentv1.RefundStatus_REFUND_STATUS_PENDING,
	domain.RefundSucceeded: paymentv1.RefundStatus_REFUND_STATUS_SUCCEEDED,
	domain.RefundFailed:    paymentv1.RefundStatus_REFUND_STATUS_FAILED,
}

var movementKinds = map[domain.MovementKind]paymentv1.MovementKind{
	domain.MovementCharge: paymentv1.MovementKind_MOVEMENT_KIND_CHARGE,
	domain.MovementRefund: paymentv1.MovementKind_MOVEMENT_KIND_REFUND,
	domain.MovementPayout: paymentv1.MovementKind_MOVEMENT_KIND_PAYOUT,
}

func toPayment(p *domain.Payment, refunds []domain.Refund) *paymentv1.Payment {
	res := &paymentv1.Payment{
		Id: p.ID, OrderId: p.OrderID, Status: statuses[p.Status], AmountYen: p.Amount, RefundedYen: p.Refunded,
		FailureReason: reasons[p.Reason], ActionUrl: p.ActionURL, CreatedAt: timestamppb.New(p.CreatedAt),
	}
	for _, r := range refunds {
		res.Refunds = append(res.Refunds, &paymentv1.Refund{
			Id: r.ID, ShopId: r.ShopID, SellerOrderId: r.SellerOrderID, ReturnId: r.ReturnID, AmountYen: r.Amount,
			Status: refundStatuses[r.Status], CreatedAt: timestamppb.New(r.CreatedAt),
		})
	}
	return res
}

package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type pushPublicKeyOutput struct {
	Body struct {
		PublicKey string `json:"public_key" doc:"VAPID public key (base64url) for PushManager.subscribe"`
	}
}

type putPushSubscriptionInput struct {
	Body struct {
		Endpoint   string `json:"endpoint" doc:"Push service URL of the subscription"`
		P256dh     string `json:"p256dh" doc:"Subscription public key (base64url)"`
		Auth       string `json:"auth" doc:"Subscription auth secret (base64url)"`
		QuietStart string `json:"quiet_start,omitempty" doc:"Quiet window start, HH:MM in quiet_tz"`
		QuietEnd   string `json:"quiet_end,omitempty" doc:"Quiet window end, HH:MM in quiet_tz"`
		QuietTZ    string `json:"quiet_tz,omitempty" doc:"IANA time zone of the quiet window"`
	}
}

type deletePushSubscriptionInput struct {
	Endpoint string `query:"endpoint" required:"true" doc:"Push service URL of the subscription"`
}

type sendPushNotificationInput struct {
	Body struct {
		Title string `json:"title" minLength:"1" maxLength:"200" pattern:"\\S" doc:"First line of the notification"`
		Body  string `json:"body,omitempty" maxLength:"1000" doc:"Text below the title"`
	}
}

type sendPushNotificationOutput struct {
	Body struct {
		Subscriptions int `json:"subscriptions" doc:"Number of browsers the notification goes to"`
	}
}

func (s *server) registerPush(api huma.API) {
	tags := []string{"push"}
	huma.Register(api, huma.Operation{OperationID: "get-push-public-key", Method: http.MethodGet,
		Path: "/api/v1/push/public-key", Summary: "Read the VAPID public key", Tags: tags,
		Errors: []int{http.StatusServiceUnavailable}},
		func(context.Context, *struct{}) (*pushPublicKeyOutput, error) {
			if s.pushPublicKey == "" {
				return nil, huma.Error503ServiceUnavailable("web push is not configured")
			}
			out := &pushPublicKeyOutput{}
			out.Body.PublicKey = s.pushPublicKey
			return out, nil
		})
	huma.Register(api, huma.Operation{OperationID: "put-push-subscription", Method: http.MethodPut,
		Path: "/api/v1/push/subscription", Summary: "Store or replace a push subscription", Tags: tags,
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusUnprocessableEntity}},
		func(ctx context.Context, in *putPushSubscriptionInput) (*struct{}, error) {
			b := in.Body
			err := s.st.PutPushSubscription(ctx, model.PushSubscription{
				Endpoint: b.Endpoint, P256dh: b.P256dh, Auth: b.Auth,
				QuietStart: b.QuietStart, QuietEnd: b.QuietEnd, QuietTZ: b.QuietTZ,
			})
			return nil, mapErr(err)
		})
	huma.Register(api, huma.Operation{OperationID: "delete-push-subscription", Method: http.MethodDelete,
		Path: "/api/v1/push/subscription", Summary: "Remove a push subscription", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deletePushSubscriptionInput) (*struct{}, error) {
			return nil, mapErr(s.st.DeletePushSubscription(ctx, in.Endpoint))
		})
	huma.Register(api, huma.Operation{OperationID: "send-push-notification", Method: http.MethodPost,
		Path: "/api/v1/push/notifications", Summary: "Send a notification to every subscribed browser", Tags: tags,
		Errors: []int{http.StatusUnprocessableEntity, http.StatusServiceUnavailable}},
		func(ctx context.Context, in *sendPushNotificationInput) (*sendPushNotificationOutput, error) {
			if s.pushMessage == nil {
				return nil, huma.Error503ServiceUnavailable("web push is not configured")
			}
			subs, err := s.st.ListPushSubscriptions(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			if !s.pushMessage(model.PushMessage{Title: in.Body.Title, Body: in.Body.Body}) {
				return nil, huma.Error503ServiceUnavailable("too many notifications are waiting, try again later")
			}
			out := &sendPushNotificationOutput{}
			out.Body.Subscriptions = len(subs)
			return out, nil
		})
}

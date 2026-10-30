// Package response renders the JSON envelopes the existing frontend consumes.
// Three shapes exist and are all preserved; changing them would break the
// client:
//
//	{statusCode, msg, body}     most controllers
//	{statusCode, msg, data}     balance, account-session, post-activation state
//	{success, statusCode, data} retrieveConnectAccountBalance only
package response

import (
	"encoding/json"
	"net/http"

	apperr "GoBank/internal/shared/errors"
)

// Envelope is the {statusCode, msg, body} shape.
type Envelope struct {
	StatusCode int            `json:"statusCode"`
	Msg        string         `json:"msg"`
	Body       any            `json:"body,omitempty"`
	Error      any            `json:"error,omitempty"`
	Extra      map[string]any `json:"-"`
}

// DataEnvelope is the {statusCode, msg, data} shape.
type DataEnvelope struct {
	StatusCode int    `json:"statusCode"`
	Msg        string `json:"msg,omitempty"`
	Data       any    `json:"data"`
}

// SuccessEnvelope is the {success, statusCode, data} shape.
type SuccessEnvelope struct {
	Success    bool `json:"success"`
	StatusCode int  `json:"statusCode"`
	Data       any  `json:"data"`
}

// Ack is the {received: true} shape Stripe webhooks expect.
type Ack struct {
	Received bool `json:"received"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// OK sends 200 with {statusCode, msg, body}.
func OK(w http.ResponseWriter, msg string, body any) {
	writeJSON(w, http.StatusOK, Envelope{StatusCode: http.StatusOK, Msg: msg, Body: body})
}

// Created sends 201 with {statusCode, msg, body}.
func Created(w http.ResponseWriter, msg string, body any) {
	writeJSON(w, http.StatusCreated, Envelope{StatusCode: http.StatusCreated, Msg: msg, Body: body})
}

// Accepted sends 202 with {statusCode, msg, body}.
func Accepted(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusAccepted, Envelope{StatusCode: http.StatusAccepted, Msg: msg})
}

// OKMsg sends 200 with {statusCode, msg} and no body.
func OKMsg(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusOK, Envelope{StatusCode: http.StatusOK, Msg: msg})
}

// OKData sends 200 with {statusCode, msg, data}.
func OKData(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, DataEnvelope{StatusCode: http.StatusOK, Data: data})
}

// OKDataWithMsg sends 200 with {statusCode, msg, data}.
func OKDataWithMsg(w http.ResponseWriter, msg string, data any) {
	writeJSON(w, http.StatusOK, DataEnvelope{StatusCode: http.StatusOK, Msg: msg, Data: data})
}

// OKSuccess sends 200 with {success, statusCode, data}.
func OKSuccess(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, SuccessEnvelope{Success: true, StatusCode: http.StatusOK, Data: data})
}

// Received sends 200 with {received: true}, the Stripe webhook acknowledgement.
func Received(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, Ack{Received: true})
}

// Failure renders an error; internal causes are omitted so raw errors are never
// serialised to clients.
func Failure(w http.ResponseWriter, err error) {
	appErr := apperr.From(err)
	writeJSON(w, appErr.HTTPStatus, Envelope{
		StatusCode: appErr.HTTPStatus,
		Msg:        appErr.Message,
		Body:       appErr.Details,
	})
}

// FailureMsg renders an ad-hoc error with an explicit status and message.
func FailureMsg(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, Envelope{StatusCode: status, Msg: msg})
}

// Validation sends 400 with {statusCode, msg, body} where body is the
// validation result object ({valid, error_count, errors}). It bypasses Failure
// so the error array survives intact for field highlighting.
func Validation(w http.ResponseWriter, body any) {
	writeJSON(w, http.StatusBadRequest, Envelope{
		StatusCode: http.StatusBadRequest,
		Msg:        "validation failed",
		Body:       body,
	})
}

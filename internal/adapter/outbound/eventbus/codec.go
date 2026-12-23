// Package eventbus implements the outbound event bus: a transactional
// Publisher (writes envelopes into outbox_events atomically with the
// business tx, EVT-10) plus a RoutingPublisher that dispatches published
// envelopes to one of two SNS topics based on the event type
// (iam.membership.events vs iam.tenant.events, §7.3).
package eventbus

import "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"

// Codec is the platform-events codec interface: Encode serialises a
// plain-JSON payload for the wire (Glue framing at SNS publish time) and
// returns the schema registry ID; Decode reverses it on the consumer side.
//
// Using events.Codec directly (rather than a local redefinition) ensures
// that every codec implementation — GlueCodec, ValidatingCodec, NoopCodec —
// satisfies the same contract that platform-events' outbox runner, SQS
// consumer and SNS publisher accept, with no silent payload-type mismatch.
type Codec = events.Codec

// NoopCodec is platform-events' identity codec: Encode returns the payload
// unchanged, Decode returns the encoded bytes unchanged. Used in dev/test
// and as the inner codec for ValidatingCodec (schema validation without
// wire encoding at outbox-enqueue time).
type NoopCodec = events.NoopCodec

# AWS IAM policy for iam-org-membership

This directory holds the reference IAM policy that must be attached to the
service's IRSA role. The application does not create the role itself — that is
managed by platform Terraform. Copy the JSON in `policy.json` into the
Terraform module or apply it directly via `aws iam create-policy` /
`aws iam put-role-policy`.

The role is assumed by the service's Kubernetes ServiceAccount via IRSA. Wire
the ARN into Helm via `serviceAccount.annotations`:

```yaml
serviceAccount:
  create: true
  annotations:
    eks.amazonaws.com/role-arn: arn:aws:iam::ACCOUNT_ID:role/iam-org-membership
```

The SAME role is assumed by every CronJob rendered from
`deploy/helm/templates/cronjobs.yaml` (all 8 reconcilers share the pod
ServiceAccount). None of them need permissions beyond the base set.

## What org-membership needs (and does NOT need)

Org-membership is a database-of-record service that publishes events and
consumes lifecycle projections. The one binary it owns is the **tenant logo**
(LLD rev 2.73): a presigned-PUT upload into the branding bucket, verified with
a HEAD, under `tenants/<tenant_id>/branding/`. That is the only S3 access, and
the grant below is scoped to that prefix. It does **not** encrypt anything with
a service-owned KMS key (RDS handles at-rest encryption transparently; the
logo bucket's own default key is the bucket owner's). If you find yourself
adding `s3:*` or a broader S3 resource, stop — User Profile owns signature
storage.

## Grants breakdown

| Sid | AWS service | Actions | Purpose | LLD ref |
|---|---|---|---|---|
| `PublishMembershipEvents` | SNS | `Publish`, `GetTopicAttributes` | RoutingPublisher fans out to `iam-membership-events` AND `iam-tenant-events` based on the event type (`domain.TopicForEvent`), not `Envelope.Source`. Both topic ARNs are required. | §7.3 |
| `ConsumeTenantAndBillingQueues` | SQS | `ReceiveMessage`, `DeleteMessage`, `GetQueueAttributes`, `GetQueueUrl`, `ChangeMessageVisibility`, `SendMessage` | Three SQS consumers (`tenant-orgm-q`, `billing-orgm-q`, `catalog-orgm-q`) and their DLQs. platform-events' DLQPublisher reads each source queue's RedrivePolicy (`GetQueueAttributes`), resolves the DLQ (`GetQueueUrl`) and forwards to it (`SendMessage`): malformed bodies, Glue decode failures, over-threshold messages, EVT-15 and schema-violation rejects, plus manual redrive. | §7.1 |
| `TenantLogoObjects` | S3 | `PutObject`, `GetObject`, `DeleteObject` on `${branding_bucket_arn}/tenants/*/branding/*` | P-36 signs a PUT that the browser performs with this role's credentials; P-37 HEADs the object (HEAD authorises as `s3:GetObject`) and deletes the replaced logo. Nothing else in the bucket is reachable. | rev 2.73 |
| `GlueSchemaRegistryReadOnly` | Glue | `GetRegistry`, `GetSchema`, `GetSchemaVersion`, `GetSchemaByDefinition`, `ListSchemas`, `QuerySchemaVersionMetadata` | The Glue codec pre-fetches schema version IDs on startup and validates every published envelope. Two registries: `iam-membership-events` and `iam-tenant-events`. Schema-registration is CI-only and lives on a separate role. | §7.3.1 |
| `CloudWatchMetricsForExporterGoroutines` | CloudWatch | `PutMetricData` (scoped to namespace `BCBP/OrgMembership`) | The five exporter goroutines started alongside the outbox runner emit four gauges (`iam_org_membership_tenant_ownerless`, `iam_org_membership_realm_sync_pending`, `iam_org_membership_pending_invitations_stale`, `iam_org_membership_parked_tenant_events_stale`) and the `iam_rls_violations_total` counter. Prometheus scrapes them via ServiceMonitor; CloudWatch mirroring is optional and namespace-scoped for cardinality safety. | §11.2 |
| `CloudWatchLogs` | Logs | `CreateLogStream`, `PutLogEvents` | Container stdout when the OTel collector is not in the log pipeline. | — |

## Explicitly out of scope

- **No S3 beyond the tenant-logo prefix.** No list, no other prefix, no other
  bucket. If a signature URL appears in an API response, it originated from
  User Profile.
- **No KMS.** RDS-at-rest encryption uses an AWS-managed key; the pod does
  not participate. No client-side envelope encryption is performed.
- **No STS AssumeRole beyond IRSA.** The pod does not chain-assume any
  cross-account roles.
- **No Keycloak Admin API access.** All Keycloak mutations go through the
  Realm Provisioner service; org-membership calls RP over HTTPS with the
  ambient service mesh mTLS.

## Rolling out

Order of operations for production:

1. Apply the new policy in Terraform / IAM console.
2. Verify each grant from within a debug pod that shares the ServiceAccount:
   ```bash
   aws sns publish --topic-arn <membership_events_topic_arn> --message test  # expect 200
   aws sqs get-queue-attributes --queue-url <tenant_orgm_queue_url>            # expect Attributes
   aws glue get-registry --registry-id.RegistryName=iam-membership-events     # expect a Registry object
   aws cloudwatch put-metric-data --namespace BCBP/OrgMembership \
       --metric-name TestMetric --value 1                                      # expect no output
   ```
3. Deploy the new image + Helm chart.
4. Watch `platform_dlq_messages_total{operation="outbox_publish"}` — a rising rate immediately after rollout
   means the policy did not apply (SNS Publish denied). Roll back if so.

## Least-privilege scoping

The SNS topic policies should also be tightened alongside the IAM policy —
each topic's resource policy should permit only this role and Workflow's
subscription filter. That is managed by platform infrastructure and is not
represented here.

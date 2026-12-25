#!/usr/bin/env bash
# Queues, topics and the bucket the `peers` profile of docker-compose.yml needs
# on top of init-floci.sh. Safe to run again.
set -euo pipefail

aws() { command aws --endpoint-url "$AWS_ENDPOINT_URL" --region "$AWS_REGION" "$@"; }

for q in membership-authz-q user-authz-q billing-authz-q tenant-authz-q tender-authz-q \
  keycloak-event-consumer-q tenant-eventconsumer-q \
  tenant-lifecycle-tenderacl-q member-removal-tenderacl-q \
  tenant-lifecycle-user-profile-q delegation-ended-user-profile-q \
  tenant-billing-q usage-billing-q \
  billing-entitlements-q tenant-entitlements-q catalog-entitlements-q membership-entitlements-q; do
  # Every consumer refuses to start without a dead-letter queue.
  aws sqs create-queue --queue-name "$q-dlq" >/dev/null
  url=$(aws sqs create-queue --queue-name "$q" --query QueueUrl --output text)
  policy="{\"deadLetterTargetArn\":\"arn:aws:sqs:$AWS_REGION:000000000000:$q-dlq\",\"maxReceiveCount\":\"5\"}"
  aws sqs set-queue-attributes --queue-url "$url" \
    --attributes "{\"RedrivePolicy\":\"${policy//\"/\\\"}\"}"
done

for t in iam-auth-events iam.user.events billing-events entitlement-events; do
  aws sns create-topic --name "$t" >/dev/null
done

aws s3 mb s3://user-profile-signatures >/dev/null 2>&1 || aws s3 ls s3://user-profile-signatures >/dev/null

echo "Peer queues ready."

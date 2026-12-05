#!/usr/bin/env bash
# Tests check-account-ids.sh on scratch trees with planted ids, and on the tool
# directory. The planted id is joined at run time. No network.
# Usage: test-check-account-ids.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-account-ids.sh"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT
ID="$(printf '%s%s' 987654 321098)"
readonly ID

failures=0

# expect NAME WANT_CODE DIR : runs the check on DIR and compares the exit code.
expect() {
	local name="$1" want="$2" got=0
	"$CHECK" "$3" >"$SCRATCH/out" 2>&1 || got=$?
	if [ "$got" -ne "$want" ]; then
		echo "FAIL: $name (want exit code $want, got $got)"
		sed 's/^/    /' "$SCRATCH/out"
		failures=$((failures + 1))
	elif grep -q "$ID" "$SCRATCH/out"; then
		echo "FAIL: $name (the output holds the id)"
		failures=$((failures + 1))
	else
		echo "PASS: $name"
	fi
}

# fresh NAME : an empty tree with one clean file; prints its path.
fresh() {
	mkdir -p "$SCRATCH/$1"
	echo "The exporter writes one row per flow." >"$SCRATCH/$1/README.md"
	echo "$SCRATCH/$1"
}

samples=(
	"registry: $ID.dkr.ecr.us-east-1.amazonaws.com/img"
	"role: arn:aws:iam::$ID:role/reader"
	"arn:aws-us-gov:sqs:us-gov-west-1:$ID:queue"
	"cloud.account.id: $ID"
	"  account_id: \"$ID\""
	"{\"recipientAccountId\":\"$ID\"}"
	"{\\\"accountId\\\":\\\"$ID\\\"}"
	"res.PutStr(\"cloud.account.id\", \"$ID\")"
	"  \"$ID\": production"
	"url: https://sqs.us-east-1.amazonaws.com/$ID/queue"
	"key: AWSLogs/$ID/CloudTrail/"
	"The role lives in account $ID."
	"The account ID is \`$ID\`."
	"| production | $ID |"
	"| \`$ID\` | reader |"
	"- set(resource.attributes[\"cloud.account.id\"], \"$ID\")"
	"statement: 'set(attributes[\"aws.account\"], \"$ID\")'"
	"aws ec2 describe-images --owner-id $ID"
	"aws ecr describe-images --registry-id=$ID"
	"aws ec2 describe-images --owners $ID"
	"url: s3://example-logs-$ID/prefix"
	"url: s3://$ID/prefix"
	"arn:aws:s3:::example-$ID-us-east-1/key"
	"bucket: example-logs-$ID"
	"Logs go to the bucket \`example-$ID\`."
	"name: aws-waf-logs-$ID"
)
n=0
for sample in "${samples[@]}"; do
	n=$((n + 1))
	tree="$(fresh "planted$n")"
	printf 'first line\n%s\n' "$sample" >"$tree/config.yaml"
	expect "planted id $n fails" 1 "$tree"
	if grep -q '^config.yaml:2$' "$SCRATCH/out"; then
		echo "PASS: planted id $n is reported by file and line"
	else
		echo "FAIL: planted id $n is reported by file and line"
		failures=$((failures + 1))
	fi
done

tree="$(fresh documentation)"
cat >"$tree/config.yaml" <<DOC
registry: 123456789012.dkr.ecr.us-east-1.amazonaws.com
role: arn:aws:iam::111122223333:role/reader
account_id: "444455556666"
cloud.account.id: 000000000000
source_account: 000000000002
project_number: 987654321098
account_id: 1234567890123
DOC
expect "documentation ids and other numbers pass" 0 "$tree"

tree="$(fresh excluded)"
printf 'exclude_files:\n  - PUB_MANIFEST.md\n  - drafts/\n  - notes.md (private)\n\n' >"$tree/PUB_MANIFEST.md"
mkdir "$tree/drafts"
echo "account_id: $ID" >"$tree/drafts/draft.md"
echo "account_id: $ID" >"$tree/notes.md"
echo "account_id: $ID" >"$tree/PUB_MANIFEST.md.extra"
expect "a published file next to excluded ones fails" 1 "$tree"
rm "$tree/PUB_MANIFEST.md.extra"
expect "unpublished files are skipped" 0 "$tree"

# A listed fixture file may keep its own count of ids and no more.
fixture=receiver/awscloudwatchreceiver/testdata/log-groups/group-1.json
tree="$(fresh fixture)"
mkdir -p "$tree/$(dirname "$fixture")"
cp "$ROOT/$fixture" "$tree/$fixture"
expect "a listed upstream fixture passes" 0 "$tree"
echo "arn:aws:iam::$ID:root" >>"$tree/$fixture"
expect "one more id in a listed fixture fails" 1 "$tree"
echo "$ID.dkr.ecr.us-east-1.amazonaws.com" >"$tree/$fixture"
expect "a registry host in a listed fixture fails" 1 "$tree"

expect "the tool directory passes" 0 "$ROOT"

if [ "$failures" -gt 0 ]; then
	echo "FAIL: $failures case(s)"
	exit 1
fi
echo "PASS: all cases"

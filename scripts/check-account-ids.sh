#!/usr/bin/env bash
# Finds AWS account ids in the published files: 12 digits in an ECR host, ARN,
# account key, quoted map key, SQS URL, AWSLogs/ key, "account <id>" prose, table
# cell, owner or account flag, bucket name, id or principal key, YAML list item, CSV
# cell, console URL, role/ fragment, or an id written as 1234-5678-9012.
# Documentation ids pass.
# Skips exclude_files: in PUB_MANIFEST.md, .git/, dist/ and binary files.
#
# Usage: check-account-ids.sh [DIR]    (default: the tool directory)
# Output: file:line per hit, never the id. Exit: 0 clean, 1 hits, 2 error.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT

readonly END='([^0-9A-Za-z]|$)'
# After a group of four: not a letter, not a digit and not another hyphenated group.
readonly GROUP_END='([^0-9A-Za-z-]|-[^0-9]|-?$)'
readonly Q="(\\\\?[\"'])?"
readonly REGISTRY='(^|[^0-9A-Za-z])[0-9]{12}\.dkr[.-]ecr'
readonly CONTEXTS=(
  "$REGISTRY"
  "arn:aws[a-z-]*:[a-z0-9-]*:[a-z0-9-]*:[0-9]{12}$END"
  "(account|Account)[A-Za-z0-9_.]*${Q}[[:space:]]*(:|=|:=|,)[[:space:]]*${Q}[0-9]{12}$END"
  "^[[:space:]]*[\"'][0-9]{12}[\"'][[:space:]]*:"
  "sqs[.-][a-z0-9-]+\\.amazonaws\\.com/[0-9]{12}$END"
  "AWSLogs/(o-[a-z0-9]+/)?[0-9]{12}$END"
  "[Aa]ccount([[:space:]]+([Ii][Dd]|number))?([[:space:]]+is)?[[:space:]]+[\"'\`(]?[0-9]{12}$END"
  '\|[[:space:]]*`?[0-9]{12}`?[[:space:]]*\|'
  "(account|Account)[A-Za-z0-9_.]*${Q}\\][[:space:]]*(,|=|==|!=)[[:space:]]*${Q}[0-9]{12}$END"
  "--(owners?|account|registry)(-ids?)?([[:space:]]+|=)${Q}[0-9]{12}$END"
  "(s3://|s3:::)([a-z0-9.-]*[.-])?[0-9]{12}$END"
  "[Bb]ucket[A-Za-z0-9_]*${Q}[[:space:]]*[:=]?[[:space:]]*[\"'\`]?[a-z0-9.-]*[.-][0-9]{12}$END"
  "aws-[a-z]+-logs-[0-9]{12}$END"
  "(^|[^0-9A-Za-z])(Id|id|ID|OwnerId|ownerId|UserId|userId|Principal|principal|AWS)[A-Za-z0-9_.]*${Q}[[:space:]]*[:=][[:space:]]*${Q}[0-9]{12}$END"
  "^[[:space:]]*-[[:space:]]+${Q}[0-9]{12}${Q}[[:space:]]*$"
  "^([^,(){}]*,)*[[:space:]]*${Q}[0-9]{12}${Q}[[:space:]]*(,|$)"
  "(^|[^0-9A-Za-z-])[0-9]{4}-[0-9]{4}-[0-9]{4}$GROUP_END"
  '(^|[^0-9A-Za-z])[0-9]{12}\.signin\.aws\.amazon\.com'
  "(console|signin)\\.aws\\.amazon\\.com/[^[:space:]]*[=/:#]${Q}[0-9]{12}$END"
  "(^|[^0-9A-Za-z])[0-9]{12}:role/"
  "role/[A-Za-z0-9+=,.@_-]*[0-9]{12}$END"
)
# Upstream fixtures with sample ids of their own: "path hits". A file passes
# with up to that many hits. A registry host is never allowed.
readonly FIXTURES="
extension/encoding/awslogsencodingextension/internal/unmarshaler/cloudtraillog/testdata/cloudtrail_log_cw.json 4
extension/encoding/awslogsencodingextension/internal/unmarshaler/cloudtraillog/testdata/cloudtrail_log_cw_expected.yaml 2
extension/encoding/awslogsencodingextension/internal/unmarshaler/cloudtraillog/testdata/cloudtrail_log_cw_reordered.json 4
extension/encoding/awslogsencodingextension/internal/unmarshaler/cloudtraillog/testdata/cloudtrail_log_cw_reordered_expected.yaml 2
extension/encoding/awslogsencodingextension/internal/unmarshaler/elb-access-log/testdata/nlb_al_valid_logs.log 2
extension/encoding/awslogsencodingextension/internal/unmarshaler/elb-access-log/testdata/nlb_al_valid_logs_expected.yaml 2
extension/encoding/awslogsencodingextension/internal/unmarshaler/elb-access-log/unmarshaler_test.go 1
extension/encoding/awslogsencodingextension/internal/unmarshaler/subscription-filter/testdata/extracted_fields_account_id.json 1
extension/encoding/awslogsencodingextension/internal/unmarshaler/subscription-filter/testdata/extracted_fields_both.json 1
extension/encoding/awslogsencodingextension/internal/unmarshaler/subscription-filter/testdata/two_records_same_extracted_fields.json 2
extension/encoding/awslogsencodingextension/internal/unmarshaler/waf/testdata/missing_webaclid_log.json 1
extension/encoding/awslogsencodingextension/internal/unmarshaler/waf/testdata/valid_log.json 2
extension/encoding/awslogsencodingextension/internal/unmarshaler/waf/testdata/valid_log_expected.yaml 1
extension/encoding/awslogsencodingextension/internal/unmarshaler/waf/testdata/valid_log_multi.json 4
extension/encoding/awslogsencodingextension/internal/unmarshaler/waf/testdata/valid_log_multi_1.yaml 1
extension/encoding/awslogsencodingextension/internal/unmarshaler/waf/testdata/valid_log_multi_2.yaml 1
"

die() {
  echo "$PROGRAM: $*" >&2
  exit 2
}

[ $# -le 1 ] || die "usage: $PROGRAM [DIR]"
case "${1:-}" in -h | --help) die "usage: $PROGRAM [DIR]" ;; esac
dir="${1:-$ROOT}"
[ -d "$dir" ] || die "$dir is not a directory"
cd -- "$dir" || die "cannot enter $dir"

# Entries under "exclude_files:" in a manifest: "  - path (note)".
excludes=""
if [ -f PUB_MANIFEST.md ]; then
  excludes="$(awk '
		/^exclude_files:/ { on = 1; next }
		on && /^[[:space:]]+-[[:space:]]/ {
			sub(/^[[:space:]]+-[[:space:]]+/, "")
			sub(/[[:space:]].*$/, "")
			print
			next
		}
		on && !/^[[:space:]]*$/ { on = 0 }
	' PUB_MANIFEST.md)"
fi

args=()
for context in "${CONTEXTS[@]}"; do
  args+=(-e "$context")
done

status=0
raw="$(LC_ALL=C grep -rnIoE --exclude-dir=.git --exclude-dir=dist "${args[@]}" .)" || status=$?
[ "$status" -le 1 ] || die "grep failed in $dir"

# Drops unpublished paths and documentation ids, applies the fixture counts,
# and prints "file:line" per remaining hit.
hits="$(printf '%s\n' "$raw" | EXCLUDES="$excludes" ALLOWED="$FIXTURES" awk '
	BEGIN {
		n = split(ENVIRON["EXCLUDES"], excluded, "\n")
		m = split(ENVIRON["ALLOWED"], rows, "\n")
		for (i = 1; i <= m; i++)
			if (split(rows[i], f, " ") == 2) allowed[f[1]] = f[2]
		split("123456789012 012345678901 210987654321 111122223333 444455556666 777788889999", d, " ")
		for (i in d) documented[d[i]] = 1
	}
	function documentation(id,    c) {
		c = substr(id, 1, 1)
		if (id in documented) return 1
		if (substr(id, 1, 11) == "00000000000") return 1
		return gsub(c, c, id) == 12
	}
	$0 == "" { next }
	{
		sub(/^\.\//, "")
		path = $0
		sub(/:.*/, "", path)
		rest = substr($0, length(path) + 2)
		line = rest
		sub(/:.*/, "", line)
		match_text = substr(rest, length(line) + 2)
		for (i = 1; i <= n; i++) {
			e = excluded[i]
			if (e == path || (e ~ /\/$/ && index(path, e) == 1)) next
		}
		if (match(match_text, /[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]/)) {
			id = substr(match_text, RSTART, 12)
		} else if (match(match_text, /[0-9][0-9][0-9][0-9]-[0-9][0-9][0-9][0-9]-[0-9][0-9][0-9][0-9]/)) {
			id = substr(match_text, RSTART, 14)
			gsub(/-/, "", id)
		} else next
		if (documentation(id)) next
		where = path ":" line
		if (match_text !~ /dkr[.-]ecr/ && (path in allowed)) {
			if (++used[path] <= allowed[path]) next
		}
		print where
	}
' | LC_ALL=C sort -u)"

if [ -n "$hits" ]; then
  printf '%s\n' "$hits"
  echo "FAIL: $(printf '%s\n' "$hits" | wc -l | tr -d ' ') line(s) with an account id in $dir"
  exit 1
fi
echo "PASS: no account id in the published files of $dir"

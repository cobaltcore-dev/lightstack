#!/bin/bash
# assert.sh — assertions on the OpenStack CLI's last output (SPEC-031).
#
# Locked API (suites depend on these names):
#   assert_rc <expected-rc>                          last osc() exit code
#   assert_jq <jq-expr> [expected]                   evaluate jq on OSC_OUT;
#                                                    without <expected>: pass when
#                                                    the expression is truthy
#                                                    (non-null, non-false)
#   assert_jq_ne <jq-expr> <unexpected>
#   assert_jq_gt <jq-expr> <number>                  numeric greater-than
#   assert_jq_type <jq-expr> <type>                  "array", "object", "string", ...
#   assert_jq_len <jq-expr> <n>                      array/object length
#   assert_contains <substring>                      OSC_OUT contains substring
#   assert_err_contains <substring>                  OSC_ERR contains substring
#   assert_regex <posix-ERE>                         OSC_OUT matches
#   api_request <method> <url>                       raw authenticated request;
#                                                    sets API_STATUS/BODY/USER/ERROR
#
# A failed assertion calls t_fail() (the case fails at t_end) and execution
# CONTINUES — later assertions in the same case still run, so one bad field
# produces one case failure with all the details, not an aborted suite.

# Guard against double-sourcing.
[[ -n "${_CLI_ASSERT_SOURCED:-}" ]] && return 0
_CLI_ASSERT_SOURCED=1

# Truncate values in error messages so a full JSON body does not flood the log.
_snip() {
    local s="$1"
    if (( ${#s} > 300 )); then
        printf '%s...' "${s:0:300}"
    else
        printf '%s' "$s"
    fi
}

# Internal: the actual jq evaluation. Sets _JQ_RESULT / _JQ_ERROR.
_jq_eval() {
    local expr="$1" out
    if out=$(printf '%s' "$OSC_OUT" | jq -r "$expr" 2>&1); then
        _JQ_RESULT="$out"
        _JQ_ERROR=""
        return 0
    fi
    _JQ_RESULT=""
    _JQ_ERROR="$out"
    return 1
}

_jq_fail() {
    t_fail "$1 (expr: $2, got: $3, stderr: ${4:-${_JQ_ERROR:-}}, output was: $(_snip "$OSC_OUT"))"
}

assert_rc() {
    local expected="$1"
    if [[ "$OSC_RC" != "$expected" ]]; then
        t_fail "exit code expected $expected, got $OSC_RC; stderr: $(_snip "$OSC_ERR")"
    fi
}

assert_jq() {
    local expr="$1" expected="${2:-}"
    if ! _jq_eval "$expr"; then
        _jq_fail "jq failed on expression" "$expr" "$_JQ_ERROR"
        return
    fi
    if (( $# >= 2 )); then
        if [[ "$_JQ_RESULT" != "$expected" ]]; then
            _jq_fail "unexpected jq result" "$expr" "want '$expected', got '$_JQ_RESULT'"
        fi
    else
        # Truthiness: null and false are falsy, everything else passes.
        if [[ -z "$_JQ_RESULT" || "$_JQ_RESULT" == "null" || "$_JQ_RESULT" == "false" ]]; then
            _jq_fail "jq expression not truthy" "$expr" "'$_JQ_RESULT'"
        fi
    fi
}

assert_jq_ne() {
    local expr="$1" unexpected="$2"
    if ! _jq_eval "$expr"; then
        _jq_fail "jq failed on expression" "$expr" "$_JQ_ERROR"
        return
    fi
    if [[ "$_JQ_RESULT" == "$unexpected" ]]; then
        _jq_fail "jq result must not equal" "$expr" "'$unexpected'"
    fi
}

assert_jq_gt() {
    local expr="$1" bound="$2"
    if ! _jq_eval "$expr"; then
        _jq_fail "jq failed on expression" "$expr" "$_JQ_ERROR"
        return
    fi
    if ! [[ "$_JQ_RESULT" =~ ^-?[0-9]+(\.[0-9]+)?$ ]]; then
        _jq_fail "jq result is not numeric" "$expr" "'$_JQ_RESULT'"
        return
    fi
    if ! awk -v a="$_JQ_RESULT" -v b="$bound" 'BEGIN { exit !(a > b) }'; then
        _jq_fail "jq result not greater than bound" "$expr" "$_JQ_RESULT <= $bound"
    fi
}

assert_jq_type() {
    local expr="$1" want="$2"
    local got
    got=$(printf '%s' "$OSC_OUT" | jq -r "$expr | type" 2>/dev/null)
    if [[ "$got" != "$want" ]]; then
        t_fail "jq type of '$expr' expected $want, got ${got:-unset}; output was: $(_snip "$OSC_OUT")"
    fi
}

assert_jq_len() {
    local expr="$1" want="$2"
    local got
    got=$(printf '%s' "$OSC_OUT" | jq -r "$expr | length" 2>/dev/null)
    if [[ "$got" != "$want" ]]; then
        t_fail "length of '$expr' expected $want, got ${got:-unset}; output was: $(_snip "$OSC_OUT")"
    fi
}

assert_contains() {
    local needle="$1"
    if [[ "$OSC_OUT" != *"$needle"* ]]; then
        t_fail "output does not contain '$needle'; output: $(_snip "$OSC_OUT")"
    fi
}

assert_err_contains() {
    local needle="$1"
    if [[ "$OSC_ERR" != *"$needle"* ]]; then
        t_fail "stderr does not contain '$needle'; stderr: $(_snip "$OSC_ERR")"
    fi
}

# Assert that the last CLI command reached an expected API error. A 404 can be
# formatted as a client-side not-found message after name resolution, so match
# both that text and the HTTP status forms emitted by keystoneauth.
assert_http_error() {
    local code="$1" pattern
    case "$code" in
        400) pattern='\(HTTP 400\)|400 Bad Request|BadRequestException' ;;
        401) pattern='\(HTTP 401\)|401 Unauthorized|UnauthorizedException' ;;
        403) pattern='\(HTTP 403\)|403 Forbidden|ForbiddenException' ;;
        404) pattern='\(HTTP 404\)|404 Not Found|NotFoundException|ResourceNotFound|No [[:alpha:] _-]+ (found for|with a (name or ID|type, name or ID) of)' ;;
        409) pattern='\(HTTP 409\)|409 Conflict|ConflictException' ;;
        *)   pattern="\(HTTP $code\)|(^|[^0-9])$code([^0-9]|$)" ;;
    esac
    if (( OSC_RC == 0 )); then
        t_fail "expected HTTP $code failure, command exited 0"
    elif ! printf '%s' "$OSC_ERR" | grep -Eiq "$pattern"; then
        t_fail "expected HTTP $code in CLI error output; stderr: $(_snip "$OSC_ERR")"
    fi
}

assert_regex() {
    local pattern="$1"
    if ! printf '%s' "$OSC_OUT" | grep -Eq "$pattern"; then
        t_fail "output does not match /$pattern/; output: $(_snip "$OSC_OUT")"
    fi
}

# api_request <method> <url> performs an authenticated raw request without changing
# OSC_* or LAST_CMD*. A {user_id} placeholder in the URL uses the token's user.
# Sets API_STATUS, API_BODY, API_USER; returns 1 with API_ERROR on probe failure.
api_request() {
    local method="$1" url="$2" auth token response
    API_STATUS="" API_BODY="" API_USER="" API_ERROR=""
    if ! auth=$(timeout -k 10 "$OSC_TIMEOUT" "$OSC_BIN" token issue -f json); then
        API_ERROR="could not authenticate the raw API request"; return 1
    fi
    if ! API_USER=$(printf '%s' "$auth" | jq -er '.user_id | select(type == "string" and length > 0)') ||
       ! token=$(printf '%s' "$auth" | jq -er '.id | select(type == "string" and length > 0)'); then
        API_ERROR="raw API request received invalid authentication JSON"; return 1
    fi
    url="${url//\{user_id\}/$API_USER}"
    if ! response=$(curl --silent --show-error --max-time "$OSC_TIMEOUT" --output - --write-out '\n%{http_code}' \
        -X "$method" -H "X-Auth-Token: $token" "$url"); then
        API_ERROR="raw API request could not reach the server"; return 1
    fi
    API_STATUS="${response##*$'\n'}"
    API_BODY="${response%$'\n'*}"
    if [[ ! "$API_STATUS" =~ ^[0-9]{3}$ ]]; then
        API_ERROR="raw API request received an invalid HTTP status"; return 1
    fi
}

# OSC 7.0.0 assumes find_application_credential returns a resource even when
# ignore_missing is true. Track its resulting exception only after independently
# proving that the authenticated API returns the credential-specific 404.
#
# $1 must be a credential *id*: the probe below GETs
# /users/{user_id}/application_credentials/{id}, which the API resolves by id
# only. A name would 404 even when the credential exists, turning a real client
# failure into a false known-failure.
assert_missing_application_credential() {
    local credential="$1" base="${OS_AUTH_URL%/}"
    if [[ "$OSC_RC" != 0 ]] && printf '%s' "$OSC_ERR" | grep -Eq "'NoneType' object (is not subscriptable|has no attribute 'id')"; then
        [[ "$base" == */v3 ]] || base="$base/v3"
        api_request GET "$base/users/{user_id}/application_credentials/$credential" || { t_fail "$API_ERROR"; return; }
        if [[ "$API_STATUS" != 404 ]] || ! printf '%s' "$API_BODY" | grep -Fiq "Could not find Application Credential: $credential"; then
            t_fail "missing-credential API probe returned HTTP $API_STATUS without the expected credential error; body: $(_snip "$API_BODY")"
            return
        fi
        t_known_failure "OSC 7.0.0 dereferences a missing application credential; the API's HTTP 404 was verified independently"
    else
        assert_http_error 404
    fi
}

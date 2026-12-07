import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import unittest


CLI_ROOT = Path(__file__).parent
CLIENT_BUG = "'NoneType' object is not subscriptable"
MISSING_BODY = json.dumps({"error": {"message": "Could not find Application Credential: missing-credential"}})


@unittest.skipUnless(shutil.which("bash") and shutil.which("jq"), "bash and jq required")
class ApplicationCredentialBaselineTests(unittest.TestCase):
    def probe(self, api_status=404, cli_error=CLIENT_BUG, *, caller="credential",
              auth_rc=0, curl_rc=0, auth_json=None, body=MISSING_BODY,
              auth_url="http://example.invalid/v3"):
        image_source = (CLI_ROOT / "suites" / "image.sh").read_text()
        start = image_source.index("_im_assert_api_status() {")
        image_helper = image_source[start:image_source.index("# --- image.create", start)]
        calls = {
            "credential": "assert_missing_application_credential missing-credential",
            "glance": '_im_assert_api_status 404 DELETE "/images/missing-image"',
            "api": 'api_request DELETE "http://example.invalid/v2/images/missing-image" || result=fail',
        }
        script = "source " + shlex.quote(str(CLI_ROOT / "lib" / "assert.sh")) + "\n"
        script += image_helper + r'''
result=pass detail=""
OSC_RC=1 OSC_OUT='{"original":true}' OSC_BIN=fakecli OSC_TIMEOUT=1
LAST_CMD="original command" LAST_CMD_MS=123
IM_GLANCE_API_BASE=http://example.invalid/v2
snapshot="$OSC_RC|$OSC_OUT|$OSC_ERR|$LAST_CMD|$LAST_CMD_MS|$OSC_BIN|$OSC_TIMEOUT"
timeout() { [[ "$1" == -k && "$2" == 10 && "$3" == 1 ]] || exit 90; shift 3; "$@"; }
fakecli() { [[ "$*" == 'token issue -f json' ]] || exit 91; printf '%s' "$AUTH_JSON"; return "$AUTH_RC"; }
curl() {
    [[ "${!#}" == "$EXPECTED_URL" ]] || return 92
    [[ "$*" == *'--max-time 1 --output -'* && "$*" == *'X-Auth-Token: probe-token'* ]] || return 93
    [[ "$*" == *"-X $EXPECTED_METHOD"* ]] || return 94
    printf '%s\n%s' "$PROBE_BODY" "$PROBE_CODE"
    return "$CURL_RC"
}
t_fail() { result=fail; detail="$*"; }
t_known_failure() { result=known; detail="$*"; }
'''
        script += calls[caller] + r'''
[[ "$snapshot" == "$OSC_RC|$OSC_OUT|$OSC_ERR|$LAST_CMD|$LAST_CMD_MS|$OSC_BIN|$OSC_TIMEOUT" ]] || exit 95
jq -n --arg result "$result" --arg detail "$detail" --arg error "${API_ERROR:-}" \
    --arg status "${API_STATUS:-}" --arg body "${API_BODY:-}" --arg user "${API_USER:-}" \
    '{result: $result, detail: $detail, error: $error, status: $status, body: $body, user: $user}'
'''
        expected_url = ("http://example.invalid/v3/users/probe-user/application_credentials/missing-credential"
                        if caller == "credential" else "http://example.invalid/v2/images/missing-image")
        env = dict(os.environ, PROBE_CODE=str(api_status), OSC_ERR=cli_error,
                   AUTH_RC=str(auth_rc), CURL_RC=str(curl_rc), OS_AUTH_URL=auth_url,
                   PROBE_BODY=body, EXPECTED_URL=expected_url,
                   EXPECTED_METHOD="GET" if caller == "credential" else "DELETE",
                   AUTH_JSON=auth_json if auth_json is not None else
                   '{"id":"probe-token","user_id":"probe-user"}')
        run = subprocess.run(["bash", "-euc", script], env=env, text=True, capture_output=True, timeout=5)
        self.assertEqual(run.returncode, 0, run.stderr)
        return json.loads(run.stdout)

    def classify(self, *args, **kwargs):
        return self.probe(*args, **kwargs)["result"]

    def test_client_bug_requires_authenticated_api_404(self):
        self.assertEqual(self.classify(), "known")

    def test_successful_api_response_cannot_be_hidden_as_client_bug(self):
        self.assertEqual(self.classify(200), "fail")

    def test_unrelated_authentication_failure_is_not_known(self):
        self.assertEqual(self.classify(404, "Unauthorized (HTTP 401)"), "fail")

    def test_fixed_client_becomes_normal_passing_assertion(self):
        self.assertEqual(self.classify(404, "Could not find application credential (HTTP 404)"), "pass")

    def test_authentication_failure_cannot_be_hidden(self):
        for caller in ("api", "credential", "glance"):
            with self.subTest(caller=caller):
                self.assertEqual(self.classify(auth_rc=1, caller=caller), "fail")

    def test_authentication_timeout_cannot_be_hidden(self):
        for caller in ("api", "credential", "glance"):
            with self.subTest(caller=caller):
                self.assertEqual(self.classify(auth_rc=124, caller=caller), "fail")

    def test_transport_failure_cannot_be_hidden(self):
        for caller in ("api", "credential", "glance"):
            with self.subTest(caller=caller):
                self.assertEqual(self.classify(curl_rc=28, caller=caller), "fail")

    def test_invalid_token_response_cannot_be_hidden(self):
        for auth_json in ('not-json', '{}', '{"id": [], "user_id": "user"}',
                          '{"id": "probe-token"}', '{"id":"", "user_id":"probe-user"}',
                          '{"id":"probe-token", "user_id":null}',
                          '{"id":"probe-token", "user_id":[]}'):
            for caller in ("api", "credential", "glance"):
                with self.subTest(auth_json=auth_json, caller=caller):
                    self.assertEqual(self.classify(auth_json=auth_json, caller=caller), "fail")

    def test_api_authentication_errors_cannot_be_hidden(self):
        for code in (401, 403, 500):
            for caller in ("credential", "glance"):
                with self.subTest(code=code, caller=caller):
                    self.assertEqual(self.classify(code, "'NoneType' object has no attribute 'id'",
                                                   caller=caller), "fail")

    def test_unrelated_404_is_not_proof_of_missing_credential(self):
        for body in ('', '{"error":{"message":"Resource could not be found."}}',
                     '{"error":{"message":"Could not find Application Credential: other-id"}}'):
            with self.subTest(body=body):
                self.assertEqual(self.classify(body=body), "fail")

    def test_versioned_and_unversioned_auth_urls_use_v3(self):
        for auth_url in ("http://example.invalid", "http://example.invalid/",
                         "http://example.invalid/v3", "http://example.invalid/v3/"):
            with self.subTest(auth_url=auth_url):
                self.assertEqual(self.classify(auth_url=auth_url), "known")

    def test_shared_request_exposes_status_body_and_user(self):
        body = '{"error": {"message": "missing image"}}\n'
        result = self.probe(caller="api", body=body)
        self.assertEqual(result["result"], "pass")
        self.assertEqual(result["status"], "404")
        self.assertEqual(result["body"], body)
        self.assertEqual(result["user"], "probe-user")
        self.assertEqual(result["error"], "")

    def test_glance_matching_status_passes_and_mismatch_reports_body(self):
        self.assertEqual(self.classify(caller="glance"), "pass")
        result = self.probe(500, caller="glance", body="upstream unavailable")
        self.assertEqual(result["result"], "fail")
        self.assertIn("HTTP 500", result["detail"])
        self.assertIn("upstream unavailable", result["detail"])

    def test_invalid_http_status_fails_both_callers(self):
        for caller in ("api", "credential", "glance"):
            with self.subTest(caller=caller):
                self.assertEqual(self.classify("invalid", caller=caller), "fail")


if __name__ == "__main__":
    unittest.main()

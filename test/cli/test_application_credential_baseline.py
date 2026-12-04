import os
from pathlib import Path
import shlex
import shutil
import subprocess
import unittest


@unittest.skipUnless(shutil.which("bash") and shutil.which("jq"), "bash and jq required")
class ApplicationCredentialBaselineTests(unittest.TestCase):
    def classify(self, api_status, cli_error, *, auth_rc=0, curl_rc=0, auth_json=None):
        assertions = Path(__file__).parent / "lib" / "assert.sh"
        script = "source " + shlex.quote(str(assertions)) + chr(10) + """
result=pass
OSC_RC=1
OSC_BIN=fakecli
OSC_TIMEOUT=1
OS_AUTH_URL=http://example.invalid/v3
timeout() { [[ "$1" == -k && "$2" == 10 && "$3" == 1 ]] || exit 90; shift 3; "$@"; }
fakecli() { printf '%s' "$AUTH_JSON"; return "$AUTH_RC"; }
curl() { printf '%s' "$PROBE_CODE"; return "$CURL_RC"; }
_snip() { printf '%s' "$1"; }
t_fail() { result=fail; }
t_known_failure() { result=known; }
assert_missing_application_credential missing-credential
printf '%s' "$result"
"""
        env = dict(os.environ, PROBE_CODE=str(api_status), OSC_ERR=cli_error,
                   AUTH_RC=str(auth_rc), CURL_RC=str(curl_rc),
                   AUTH_JSON=auth_json if auth_json is not None else
                   '{"id":"probe-token","user_id":"probe-user"}')
        run = subprocess.run(["bash", "-c", script], env=env, text=True, capture_output=True, timeout=5)
        self.assertEqual(run.returncode, 0, run.stderr)
        return run.stdout

    def test_client_bug_requires_authenticated_api_404(self):
        self.assertEqual(self.classify(404, "'NoneType' object is not subscriptable"), "known")

    def test_successful_api_response_cannot_be_hidden_as_client_bug(self):
        self.assertEqual(self.classify(200, "'NoneType' object is not subscriptable"), "fail")

    def test_unrelated_authentication_failure_is_not_known(self):
        self.assertEqual(self.classify(404, "Unauthorized (HTTP 401)"), "fail")

    def test_fixed_client_becomes_normal_passing_assertion(self):
        self.assertEqual(self.classify(404, "Could not find application credential (HTTP 404)"), "pass")

    def test_authentication_failure_cannot_be_hidden(self):
        self.assertEqual(self.classify(404, "'NoneType' object is not subscriptable", auth_rc=1), "fail")

    def test_authentication_timeout_cannot_be_hidden(self):
        self.assertEqual(self.classify(404, "'NoneType' object is not subscriptable", auth_rc=124), "fail")

    def test_transport_failure_cannot_be_hidden(self):
        self.assertEqual(self.classify(404, "'NoneType' object is not subscriptable", curl_rc=28), "fail")

    def test_invalid_token_response_cannot_be_hidden(self):
        for auth_json in ('not-json', '{}', '{"id": [], "user_id": "user"}'):
            with self.subTest(auth_json=auth_json):
                self.assertEqual(self.classify(404, "'NoneType' object is not subscriptable",
                                               auth_json=auth_json), "fail")

    def test_api_authentication_errors_cannot_be_hidden(self):
        for code in (401, 403, 500):
            with self.subTest(code=code):
                self.assertEqual(self.classify(code, "'NoneType' object has no attribute 'id'"), "fail")

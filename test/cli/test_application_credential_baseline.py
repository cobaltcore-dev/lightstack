import os
from pathlib import Path
import shlex
import shutil
import subprocess
import unittest


@unittest.skipUnless(shutil.which("bash") and shutil.which("jq"), "bash and jq required")
class ApplicationCredentialBaselineTests(unittest.TestCase):
    def classify(self, api_status, cli_error):
        assertions = Path(__file__).parent / "lib" / "assert.sh"
        script = "source " + shlex.quote(str(assertions)) + chr(10) + """
result=pass
OSC_RC=1
OSC_BIN=fakecli
OSC_TIMEOUT=1
OS_AUTH_URL=http://example.invalid/v3
fakecli() { printf '%s' '{"id":"probe-token","user_id":"probe-user"}'; }
curl() { printf '%s' "$PROBE_CODE"; }
_snip() { printf '%s' "$1"; }
t_fail() { result=fail; }
t_known_failure() { result=known; }
assert_missing_application_credential missing-credential
printf '%s' "$result"
"""
        env = dict(os.environ, PROBE_CODE=str(api_status), OSC_ERR=cli_error)
        run = subprocess.run(["bash", "-c", script], env=env, text=True, capture_output=True)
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

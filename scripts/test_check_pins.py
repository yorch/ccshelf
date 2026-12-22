"""Unit tests for check-pins.sh. Run with:

    python3 -I -m unittest discover -s scripts -p 'test_check_pins.py'
"""

import os
import subprocess
import tempfile
import unittest

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "check-pins.sh")
SHA = "0123456789abcdef0123456789abcdef01234567"


def check(step):
    """Run check-pins.sh on a workflow with the given step text; return (exit code, output)."""
    with tempfile.TemporaryDirectory() as tmp:
        path = os.path.join(tmp, "w.yml")
        with open(path, "w", encoding="utf-8") as f:
            f.write("jobs:\n  a:\n    steps:\n" + step + "\n")
        env = dict(os.environ, CHECK_PINS_OFFLINE="1")
        p = subprocess.run(["bash", SCRIPT, path], env=env, text=True, capture_output=True, check=False)
        return p.returncode, p.stdout + p.stderr


class CheckPinsTest(unittest.TestCase):
    def test_accepted(self):
        for step in (
            "      - uses: a/b@%s # v1.2.3" % SHA,
            "      - { uses: a/b@%s, with: {} } # v1.2.3" % SHA,
            "      - uses: ./action",
            '      # "uses": a/b@main',
            "      - run: echo this step uses nothing",
            "      - name: reuses : a cache",
            "      - uses: a/b@%s # v1.2.3 (don't change)" % SHA,
            '      - { name: "a#b", uses: a/b@%s } # v1.2.3' % SHA,
            '      - run: echo "{\\"tag\\":1}" # uses nothing',
        ):
            code, out = check(step)
            self.assertEqual(code, 0, (step, out))

    def test_refused(self):
        for step in (
            "      - uses: evil/action@main",
            '      - "uses": evil/action@main',
            "      - 'uses': evil/action@main",
            "      - uses : evil/action@main",
            '      - "uses" : evil/action@main',
            '      - { "uses": evil/action@main }',
            '      - {"uses":evil/action@main}',
            "      - { name: x, uses : evil/action@main }",
            '      - "uses": a/b@%s # v1.2.3' % SHA,
            "      - uses:\n          evil/action@main",
            '      - {name: "a#b", uses: evil/action@main}',
            '      - {name: "a #b", uses: evil/action@main}',
            "      - {name: 'a # b', uses: evil/action@main}",
            '      - {name: "a # b", "uses": evil/action@main}',
            '      - {name: "a\n          # b", uses: evil/action@main}',
            '      - {name: "uses: ./x", uses: evil/action@main}',
            "      - [{uses: ./x}, {uses: evil/action@main}]",
            '      - "\\u0075ses": evil/action@main',
            '      - {name: x, "\\x75s\\x65s": evil/action@main}',
        ):
            code, out = check(step)
            self.assertEqual(code, 1, (step, out))


if __name__ == "__main__":
    unittest.main()

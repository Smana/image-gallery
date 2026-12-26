#!/usr/bin/env python3
"""Run the contract tests in the given files and report each one as JUnit, for Maku's test contract.

    python3 scripts/contract_tests.py tests/contract/filename_test.go

Every top-level test of those files is reported, whatever happens to it: a test that does not compile,
because the code it describes does not exist yet, is a failed test. But when the application itself
does not build, nothing ran, and no report is written: a broken tree is not a red test.
"""
import json
import os
import pathlib
import re
import subprocess
import sys
from xml.sax.saxutils import quoteattr

ROOT = pathlib.Path(__file__).resolve().parent.parent
TEST = re.compile(r"^func (Test[A-Z0-9_]\w*)\(\w+ \*testing\.T\)", re.M)


def go(*args: str) -> subprocess.CompletedProcess:
    return subprocess.run(["go", *args], cwd=ROOT, capture_output=True, text=True)


def main(files: list[str]) -> int:
    if not files:
        print("usage: contract_tests.py FILE...", file=sys.stderr)
        return 2
    build = go("build", "./...")
    if build.returncode:
        print("the application does not build, no test ran:\n" + build.stderr, file=sys.stderr)
        return 1

    packages: dict[str, set[str]] = {}
    for name in files:
        path = (ROOT / name).resolve()
        found = TEST.findall(path.read_text())
        packages.setdefault(str(path.parent.relative_to(ROOT)), set()).update(found)

    cases, red = [], 0
    for package, tests in sorted(packages.items()):
        if not tests:
            continue
        out = go("test", "-json", "-count=1", "-run", "^(%s)$" % "|".join(sorted(tests)), "./" + package)
        results = {}
        for line in out.stdout.splitlines():
            try:
                event = json.loads(line)
            except ValueError:
                continue
            if event.get("Test") in tests and event.get("Action") in ("pass", "fail", "skip"):
                results[event["Test"]] = event["Action"]
        for test in sorted(tests):
            result = results.get(test, "fail")  # no result: it did not compile, or the package died
            red += result == "fail"
            print("%s  %s::%s" % (result.upper(), package, test))
            body = {"pass": "", "skip": "<skipped/>", "fail": "<failure/>"}[result]
            cases.append("<testcase classname=%s name=%s>%s</testcase>" % (quoteattr(package), quoteattr(test), body))
        if out.returncode:
            text = [json.loads(l).get("Output", "") if l.startswith("{") else l + "\n" for l in out.stdout.splitlines()]
            print("".join(text)[-8000:] + out.stderr[-4000:])

    report = os.environ.get("AGENT_TEST_REPORT")
    if report and cases:
        pathlib.Path(report).write_text('<testsuite name="contract">%s</testsuite>\n' % "".join(cases))
    return 1 if red or not cases else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))

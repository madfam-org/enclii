"""Every test file under tests/scripts is run by some workflow.

CI runs this directory file by file: each workflow step names the files it
runs. A new file that no step names never runs, and nothing says so.
test_janua_staging_rbac.py was red on main through three merges (#1037,
#1039, #1040) that way, and three more files had never run in CI at all.

This test fails when a test file here is named in no workflow. The fix is to
add the file to a step in .github/workflows/ (a pull request that does so
cannot go through the label merge train; it is merged by hand).
"""

from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
TESTS = ROOT / "tests" / "scripts"
WORKFLOWS = ROOT / ".github" / "workflows"


def script_test_files():
    return sorted(
        p.name for pattern in ("test_*.py", "test_*.sh") for p in TESTS.glob(pattern)
    )


def workflow_text():
    return "\n".join(
        p.read_text()
        for pattern in ("*.yml", "*.yaml")
        for p in sorted(WORKFLOWS.glob(pattern))
    )


def test_every_script_test_file_is_named_in_a_workflow():
    text = workflow_text()
    unrun = [name for name in script_test_files() if f"tests/scripts/{name}" not in text]
    assert not unrun, (
        "named in no workflow, so CI never runs them: " + ", ".join(unrun)
    )


def test_the_guard_sees_the_files_it_guards():
    # A glob that silently matches nothing would make the test above pass
    # for the wrong reason.
    names = script_test_files()
    assert Path(__file__).name in names
    assert len(names) >= 50

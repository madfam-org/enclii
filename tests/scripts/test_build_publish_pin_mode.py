"""How build-publish.yml puts a digest pin on a branch that may refuse pushes.

On 2026-12-22 pliego's `main` required 11 status checks. The pin job pushed to
it, GitHub answered GH006, and the job retried five times and blamed push
contention (run 51237989984). These tests cover both answers to that:

- `pin_mode: direct` (the default) fails at once with GitHub's own reason;
- `pin_mode: pull-request` proposes the pin on a branch, opens the pull request
  or hands over a link, holds the lifecycle event back until the merge, and
  does not rebuild when the pin lands.

Every step's script is run verbatim from the workflow, against a throwaway bare
origin whose hook refuses `main` with GitHub's own text. `curl`, `kustomize` and
`sleep` are shims; nothing here talks to GitHub, a registry or Enclii.
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

import pytest
import yaml

REPO = Path(__file__).resolve().parents[2]
DOC = yaml.safe_load((REPO / ".github/workflows/build-publish.yml").read_text())
JOBS = DOC["jobs"]
INPUTS = DOC.get("on", DOC.get(True))["workflow_call"]["inputs"]

PREFIX = "ghcr.io/madfam-org/fixture"
OVERLAY = "infra/k8s/production"
MANIFEST = f"{OVERLAY}/kustomization.yaml"
OLD = "sha256:" + "0" * 64
OURS = "sha256:" + "a" * 64
THEIRS = "sha256:" + "b" * 64
RUN_ID = "4242"

GH006 = """error: GH006: Protected branch update failed for refs/heads/main.

- 11 of 11 required status checks are expected."""
GH013 = """error: GH013: Repository rule violations found for refs/heads/main.

- Changes must be made through a pull request."""

KUSTOMIZE = f"""#!{sys.executable}
import sys, yaml
assert sys.argv[1:4] == ["edit", "set", "image"]
name, target = sys.argv[4].split("=", 1)
new_name, digest = target.split("@", 1)
doc = yaml.safe_load(open("kustomization.yaml"))
images = [i for i in doc.get("images", []) if i["name"] != name]
images.append({{"digest": digest, "name": name, "newName": new_name}})
doc["images"] = sorted(images, key=lambda i: i["name"])
yaml.safe_dump(doc, open("kustomization.yaml", "w"), sort_keys=False)
"""

# Answers in the order given by $CURL_ANSWERS ([[status, body], ...]; the last
# one repeats) and logs every call.
CURL = f"""#!{sys.executable}
import json, os, pathlib, sys
args, log = sys.argv[1:], pathlib.Path(os.environ["CURL_LOG"])
calls = json.loads(log.read_text()) if log.exists() else []
data = args[args.index("--data-binary") + 1] if "--data-binary" in args else None
if data == "@-":
    data = sys.stdin.read()
answers = json.loads(os.environ["CURL_ANSWERS"])
status, body = answers[min(len(calls), len(answers) - 1)]
calls.append({{"args": args, "data": data}})
log.write_text(json.dumps(calls))
pathlib.Path(args[args.index("-o") + 1]).write_text(json.dumps(body))
sys.stdout.write(str(status))
"""


def step(job: str, name: str) -> dict:
    return next(s for s in JOBS[job]["steps"] if s.get("name") == name)


def git(cwd: Path, *args: str) -> str:
    env = {**os.environ, "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull}
    return subprocess.run(["git", *args], cwd=cwd, env=env, check=True, capture_output=True, text=True).stdout.strip()


def manifest(**digests: str) -> str:
    images = [{"digest": d, "name": f"{PREFIX}/{n}", "newName": f"{PREFIX}/{n}"} for n, d in sorted(digests.items())]
    return yaml.safe_dump({"resources": ["app.yaml"], "images": images}, sort_keys=False)


class World:
    """A bare origin, a second clone that lands other work, and the runner."""

    def __init__(self, tmp: Path, **digests: str):
        self.tmp = tmp
        self.bare, self.other, self.runner = tmp / "origin.git", tmp / "other", tmp / "runner"
        git(tmp, "init", "-q", "--bare", "-b", "main", str(self.bare))
        git(tmp, "clone", "-q", str(self.bare), str(self.other))
        self.land({MANIFEST: manifest(**(digests or {"api": OLD})), "src/app.py": "v1\n"}, "base")
        self.checkout()
        self.bin = tmp / "bin"
        self.bin.mkdir()
        for name, body in {"kustomize": KUSTOMIZE, "curl": CURL, "sleep": "#!/bin/sh\nexit 0\n"}.items():
            (self.bin / name).write_text(body)
            (self.bin / name).chmod(0o755)

    def land(self, files: dict[str, str], message: str) -> str:
        for path, text in files.items():
            (self.other / path).parent.mkdir(parents=True, exist_ok=True)
            (self.other / path).write_text(text)
        git(self.other, "add", "-A")
        git(self.other, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-qm", message)
        git(self.other, "push", "-q", "origin", "HEAD:main")
        return git(self.other, "rev-parse", "HEAD")

    def checkout(self) -> None:
        """What actions/checkout leaves behind for a run on the current tip."""
        self.runner = self.tmp / f"runner-{git(self.bare, 'rev-parse', 'main')[:8]}"
        git(self.tmp, "clone", "-q", str(self.bare), str(self.runner))
        self.sha = git(self.runner, "rev-parse", "HEAD")

    def refuse_main(self, text: str) -> None:
        hook = self.bare / "hooks" / "pre-receive"
        hook.write_text(
            "#!/bin/sh\nwhile read old new ref; do\n"
            f'  if [ "$ref" = refs/heads/main ]; then echo push >> "{self.tmp}/refusals"; cat >&2 <<\'EOF\'\n{text}\nEOF\n    exit 1; fi\n'
            "done\n"
        )
        hook.chmod(0o755)

    @property
    def refusals(self) -> int:
        log = self.tmp / "refusals"
        return len(log.read_text().splitlines()) if log.exists() else 0

    def show(self, ref: str, path: str = MANIFEST) -> str:
        return git(self.bare, "show", f"{ref}:{path}") + "\n"

    def branches(self) -> list[str]:
        return git(self.bare, "for-each-ref", "--format=%(refname:short)", "refs/heads").split()

    def run(self, script: str, substitutions: dict[str, str] | None = None, **env: str):
        for expression, value in (substitutions or {}).items():
            script = script.replace("${{ " + expression + " }}", value)
        assert "${{" not in script, "an expression was left in the script"
        output = self.tmp / "output"
        output.write_text("")
        full = {
            **os.environ,
            "PATH": f"{self.bin}{os.pathsep}{os.environ['PATH']}",
            "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull,
            "GITHUB_OUTPUT": str(output), "GITHUB_STEP_SUMMARY": str(self.tmp / "summary"),
            "GITHUB_WORKSPACE": str(self.runner), "GITHUB_SHA": self.sha, "GITHUB_RUN_ID": RUN_ID,
            "GITHUB_REF": "refs/heads/main", "GITHUB_REF_NAME": "main", "GITHUB_REF_TYPE": "branch",
            "GITHUB_REPOSITORY": "madfam-org/fixture", "GITHUB_REPOSITORY_OWNER": "madfam-org",
            "GITHUB_SERVER_URL": "https://github.com", "GITHUB_API_URL": "https://api.github.com",
            "IMAGE_PREFIX": PREFIX, "KUSTOMIZATION_PATH": OVERLAY,
            "CURL_LOG": str(self.tmp / "curl.json"),
            **env,
        }
        result = subprocess.run(["bash", "-c", script], cwd=self.runner, env=full,
                                capture_output=True, text=True, timeout=60)
        result.outputs = dict(line.split("=", 1) for line in output.read_text().splitlines())
        result.said = result.stdout + result.stderr
        return result

    def pin(self, digests: dict[str, str] | None = None, **env: str):
        """The two steps that matter: edit the manifest, then commit and push."""
        (self.runner / "digests").mkdir(exist_ok=True)
        for name, digest in (digests or {"api": OURS}).items():
            (self.runner / "digests" / f"{name}.txt").write_text(f"{name}={digest}\n")
            subprocess.run([str(self.bin / "kustomize"), "edit", "set", "image", f"{PREFIX}/{name}={PREFIX}/{name}@{digest}"],
                           cwd=self.runner / OVERLAY, check=True)
        return self.run(step("pin", "Commit & push digest update")["run"], {"github.sha": self.sha},
                        **{"REQUIRE_IMAGE_SCAN": "false", "CI_USER_NAME": "ci", "CI_USER_EMAIL": "ci@example.test", **env})

    def curl_calls(self) -> list[dict]:
        return json.loads((self.tmp / "curl.json").read_text())


@pytest.fixture
def world(tmp_path):
    return World(tmp_path)


# --- what callers depend on -------------------------------------------------

def test_the_default_is_the_direct_push():
    assert INPUTS["pin_mode"]["default"] == "direct"
    assert INPUTS["pin_mode"]["required"] is False


def test_no_job_asks_for_more_than_every_caller_already_grants():
    """GitHub refuses the whole run at startup otherwise, skipped jobs included."""
    assert "permissions" not in DOC, "a workflow-level block would cap what pin-pull-request inherits"
    for name, job in JOBS.items():
        if name == "pin-pull-request":
            assert "permissions" not in job, "it must inherit the caller's grant"
            continue
        assert set(job["permissions"]) <= {"contents", "packages", "id-token"}, name


# --- direct mode ------------------------------------------------------------

@pytest.mark.parametrize("text,reason", [(GH006, "11 of 11 required status checks are expected."),
                                         (GH013, "Changes must be made through a pull request.")])
def test_direct_push_refused_by_rule_fails_at_once_with_the_real_reason(world, text, reason):
    world.refuse_main(text)

    result = world.pin()

    assert result.returncode == 1, result.said
    assert world.refusals == 1, "a refusal by rule must not be retried"
    assert reason in next(line for line in result.stdout.splitlines() if line.startswith("::error title="))
    assert "pin_mode: pull-request" in result.stdout
    assert "moving faster" not in result.said and "non-fast-forward" not in result.said
    assert result.outputs == {"push_refusal": "protected"}


def test_direct_push_still_wins_a_race(world):
    world.land({"src/app.py": "v2\n"}, "someone else's merge")

    result = world.pin(PIN_MODE="direct")

    assert result.returncode == 0, result.said
    assert "push attempt 1 rejected (non-fast-forward)" in result.stdout
    assert world.show("main") == manifest(api=OURS)
    assert world.show("main", "src/app.py") == "v2\n"
    assert result.outputs == {"pin_commit": git(world.bare, "rev-parse", "main")}


def test_direct_push_refused_for_another_reason_keeps_the_five_attempts(world):
    world.refuse_main("temporarily unavailable")

    result = world.pin()

    assert result.returncode == 1
    assert world.refusals == 5
    assert "after 5 attempts" in result.stdout
    assert "push_refusal" not in result.outputs


# --- pull-request mode: the branch ------------------------------------------

def test_the_pin_goes_to_its_own_branch_and_main_is_not_touched(world):
    world.refuse_main(GH006)

    result = world.pin(PIN_MODE="pull-request")

    branch = f"ci/pin-infra-k8s-production-{world.sha[:12]}-{RUN_ID}"
    assert result.returncode == 0, result.said
    assert world.refusals == 0, "it must not even try to push to main"
    assert result.outputs == {"pin_state": "proposed", "pin_branch": branch,
                              "pin_images": json.dumps([{"name": "api", "digest": OURS}], separators=(",", ":"))}
    assert world.show("main") == manifest(api=OLD)
    assert world.show(branch) == manifest(api=OURS)
    assert git(world.bare, "log", "-1", "--format=%s", branch) == f"ci: pin image digests from {world.sha}"
    assert git(world.bare, "diff", "--name-only", "main", branch) == MANIFEST


def test_the_branch_is_cut_from_the_tip_of_main_not_from_the_built_commit(world):
    tip = world.land({"src/app.py": "v2\n"}, "merged during the build")

    result = world.pin(PIN_MODE="pull-request")

    assert git(world.bare, "rev-parse", f"{result.outputs['pin_branch']}~1") == tip


def test_no_branch_when_main_already_carries_the_digests(world):
    tip = world.land({MANIFEST: manifest(api=OURS)}, "pinned meanwhile")

    result = world.pin(PIN_MODE="pull-request")

    assert result.returncode == 0, result.said
    assert result.outputs == {"pin_commit": tip}
    assert world.branches() == ["main"]


def test_a_rerun_keeps_the_commit_whose_checks_already_ran(world):
    # A minute apart, or a second push would recreate the very same commit.
    first = world.pin(PIN_MODE="pull-request", GIT_COMMITTER_DATE="2026-01-01T00:00:00Z").outputs
    commit = git(world.bare, "rev-parse", first["pin_branch"])
    git(world.runner, "reset", "-q", "--hard", world.sha)

    second = world.pin(PIN_MODE="pull-request", GIT_COMMITTER_DATE="2026-01-01T00:01:00Z")

    assert second.returncode == 0, second.said
    assert second.outputs == first
    assert git(world.bare, "rev-parse", first["pin_branch"]) == commit


def test_merging_an_older_pin_after_a_newer_one_conflicts_instead_of_rolling_back(world):
    older = world.pin(PIN_MODE="pull-request").outputs["pin_branch"]
    world.land({MANIFEST: manifest(api=THEIRS)}, "a newer pin was merged first")

    merge = subprocess.run(["git", "merge-tree", "--write-tree", "main", older], cwd=world.bare, capture_output=True, text=True)

    assert merge.returncode == 1
    assert "CONFLICT" in merge.stdout


@pytest.mark.parametrize("refusing_call", [1, 2, 3])
def test_a_changed_scan_ledger_stops_the_proposal(world, refusing_call):
    """require_image_scan: the sealed ledger is checked before every write."""
    root = world.tmp / "scan"
    root.mkdir()
    (root / "scan.py").write_text(
        "import pathlib,sys\nlog=pathlib.Path(__file__).with_name('calls');n=len(log.read_text())+1 if log.exists() else 1\n"
        f"log.write_text('x'*n);sys.exit(1 if n=={refusing_call} else 0)\n")

    result = world.pin(PIN_MODE="pull-request", REQUIRE_IMAGE_SCAN="true",
                       PREPIN_SCAN_ROOT=str(root), PREPIN_SCAN_LEDGER_SHA256="sealed")

    assert result.returncode != 0
    assert len((root / "calls").read_text()) == refusing_call
    assert world.branches() == ["main"]


def test_a_tag_cannot_be_proposed_to(world):
    result = world.pin(PIN_MODE="pull-request", GITHUB_REF_TYPE="tag", GITHUB_REF_NAME="v1")

    assert result.returncode == 1
    assert "needs a branch" in result.stdout


# --- pull-request mode: opening it ------------------------------------------

NOT_PERMITTED = [403, {"message": "GitHub Actions is not permitted to create or approve pull requests."}]
OPEN_URL = "https://github.com/madfam-org/fixture/pull/7"


def open_pull_request(world, *answers, opened_by="github-token", images=1):
    pins = [{"name": f"svc{i}", "digest": OURS} for i in range(images)]
    return world.run(step("pin-pull-request", "Open the pull request, or hand over the link")["run"],
                     GH_TOKEN="fixture", OPENED_BY=opened_by, PIN_BRANCH="ci/pin-x", PIN_IMAGES=json.dumps(pins),
                     CURL_ANSWERS=json.dumps(answers))


def test_it_opens_the_pull_request_when_github_allows_it(world):
    result = open_pull_request(world, [201, {"html_url": OPEN_URL}])

    assert result.outputs == {"state": "opened", "url": OPEN_URL}, result.said
    sent = json.loads(world.curl_calls()[0]["data"])
    assert (sent["head"], sent["base"], sent["title"]) == ("ci/pin-x", "main", f"ci: pin image digests from {world.sha}")
    assert f"{PREFIX}/svc0@{OURS}" in sent["body"]
    assert "Approve workflows to run" in (world.tmp / "summary").read_text()


def test_a_commit_token_starts_the_checks_so_nobody_is_told_to_approve_them(world):
    open_pull_request(world, [201, {"html_url": OPEN_URL}], opened_by="commit-token")

    assert "Approve workflows to run" not in (world.tmp / "summary").read_text()


def test_when_actions_may_not_open_pull_requests_it_hands_over_a_prefilled_link(world):
    result = open_pull_request(world, NOT_PERMITTED)

    assert result.returncode == 0, result.said
    assert result.outputs["state"] == "link"
    link = urlsplit(result.outputs["url"])
    assert link.path == "/madfam-org/fixture/compare/main...ci/pin-x"
    query = parse_qs(link.query)
    assert query["quick_pull"] == ["1"]
    assert query["title"] == [f"ci: pin image digests from {world.sha}"]
    assert f"{PREFIX}/svc0@{OURS}" in query["body"][0]
    assert "not permitted to create" in result.stdout
    assert len(world.curl_calls()) == 1, "a refusal is not retried"


def test_a_very_long_body_is_left_out_of_the_link(world):
    result = open_pull_request(world, NOT_PERMITTED, images=60)

    assert "body" not in parse_qs(urlsplit(result.outputs["url"]).query)


def test_a_rerun_finds_the_pull_request_it_opened_before(world):
    result = open_pull_request(world, [422, {"message": "Validation Failed", "errors": [{"message": "A pull request already exists"}]}],
                               [200, [{"html_url": OPEN_URL}]])

    assert result.outputs == {"state": "opened", "url": OPEN_URL}, result.said
    assert "head=madfam-org:ci/pin-x" in world.curl_calls()[1]["args"]


def test_a_server_error_is_retried_and_then_degrades_to_the_link(world):
    recovered = open_pull_request(world, [502, {}], [201, {"html_url": OPEN_URL}])
    assert recovered.outputs["state"] == "opened"

    (world.tmp / "curl.json").unlink()
    down = open_pull_request(world, [502, {}])
    assert down.outputs["state"] == "link"
    assert len(world.curl_calls()) == 3


# --- pull-request mode: the merge -------------------------------------------

SERVICES = json.dumps([{"name": n, "dockerfile": f"{n}/Dockerfile", "paths": n} for n in ("api", "web")])


def detect(world, mode="pull-request", event="push", override="", before=""):
    return world.run(step("detect-changes", "Compute service matrix")["run"],
                     {"github.event.inputs.services || ''": override, "github.event.before || ''": before,
                      "github.sha": world.sha},
                     SERVICES_INPUT=SERVICES, REBUILD_ALL_PATHS=INPUTS["rebuild_all_paths"]["default"],
                     PIN_MODE=mode, GITHUB_EVENT_NAME=event)


def built(result) -> list[str]:
    return sorted(s["name"] for s in json.loads(result.outputs["matrix"]))


def merge(world, files, message):
    before = world.sha
    world.land(files, message)
    world.checkout()
    return before


def test_a_merged_pin_builds_nothing(world):
    before = merge(world, {MANIFEST: manifest(api=OURS)}, f"ci: pin image digests from {'1' * 40} (#7)")

    for known in (before, "", "f" * 40):  # known, absent, not in the shallow clone
        assert detect(world, before=known).outputs == {"matrix": "[]", "any": "false", "pin_landed": "true"}


def test_the_same_push_in_direct_mode_still_rebuilds_everything(world):
    before = merge(world, {MANIFEST: manifest(api=OURS)}, "a hand-made pin")

    result = detect(world, mode="direct", before=before)

    assert built(result) == ["api", "web"]
    assert "pin_landed" not in result.outputs


@pytest.mark.parametrize("files,event", [
    ({MANIFEST: manifest(api=OURS).replace("app.yaml", "other.yaml")}, "push"),
    ({MANIFEST: manifest(api=OURS), "infra/k8s/production/app.yaml": "kind: Deployment\n"}, "push"),
    ({MANIFEST: manifest(api=OURS)}, "workflow_dispatch"),
])
def test_anything_more_than_a_merged_pin_is_a_normal_build(world, files, event):
    before = merge(world, files, "change")

    assert built(detect(world, event=event, before=before)) == ["api", "web"]


def test_an_unknown_mode_is_refused_before_anything_is_built(world):
    result = detect(world, mode="pull_request")

    assert result.returncode == 1
    assert "Unknown pin_mode" in result.stdout


def landed(world):
    return world.run(step("notify-landed-pin", "Read the digests that landed")["run"], SERVICES_INPUT=SERVICES)


def test_only_the_digests_that_moved_are_reported_with_their_source_commit(tmp_path):
    world = World(tmp_path, api=OLD, web=OLD, elsewhere=OLD)
    merge(world, {MANIFEST: manifest(api=OURS, web=OLD, elsewhere=THEIRS)}, f"ci: pin image digests from {'1' * 40} (#7)")

    result = landed(world)

    assert result.outputs == {"count": "1", "source_sha": "1" * 40}, result.said
    assert [p.name for p in (world.runner / "digests").iterdir()] == ["api.txt"]
    assert (world.runner / "digests/api.txt").read_text() == f"api={OURS}\n"


def test_a_long_images_list_does_not_make_an_unchanged_digest_look_new(tmp_path):
    """More than a pipe holds: `… | grep -q` under pipefail would misread it."""
    padding = {f"n{i:02}{'x' * 4000}": OLD for i in range(40)}
    world = World(tmp_path, api=OLD, web=OLD, **padding)
    merge(world, {MANIFEST: manifest(api=OLD, web=OURS, **padding)}, "pin")

    assert landed(world).outputs["count"] == "1"
    assert [p.name for p in (world.runner / "digests").iterdir()] == ["web.txt"]


def test_a_revert_reports_itself_not_the_commit_it_reverts(world):
    merge(world, {MANIFEST: manifest(api=THEIRS)}, f'Revert "ci: pin image digests from {"1" * 40}" (#8)')

    assert landed(world).outputs == {"count": "1", "source_sha": world.sha}


def test_the_images_list_is_read_whatever_the_key_order_and_quoting(world):
    text = (f'images:\n  - name: "{PREFIX}/api"  # the API\n    newName: {PREFIX}/api\n    digest: "{OURS}"\n'
            f"  - digest: {THEIRS}\n    name: {PREFIX}/web\nlabels:\n  - name: {PREFIX}/api\n    digest: {OLD}\n")
    merge(world, {MANIFEST: text}, "pin")

    assert landed(world).outputs["count"] == "2"
    assert (world.runner / "digests/api.txt").read_text() == f"api={OURS}\n"
    assert (world.runner / "digests/web.txt").read_text() == f"web={THEIRS}\n"


def test_the_lifecycle_event_waits_for_the_merge_and_names_the_built_commit(world):
    assert "steps.commit.outputs.pin_state != 'proposed'" in step("pin", "Notify enclii lifecycle")["if"]
    notify = step("notify-landed-pin", "Notify enclii lifecycle")
    assert notify["run"] == step("pin", "Notify enclii lifecycle")["run"]
    (world.runner / "digests").mkdir()
    (world.runner / "digests/api.txt").write_text(f"api={OURS}\n")

    env = {"ENCLII_TOKEN": "fixture", "ENCLII_API_URL": "https://enclii.example.test", "EVENT": "image-digest-committed",
           "CURL_ANSWERS": json.dumps([[201, {}]])}
    assert world.run(notify["run"], PIN_SOURCE_SHA="1" * 40, **env).returncode == 0
    assert world.run(notify["run"], **env).returncode == 0

    after_merge, direct = (json.loads(call["data"]) for call in world.curl_calls())
    assert after_merge["commit_sha"] == "1" * 40
    assert direct["commit_sha"] == world.sha, "the direct path keeps reporting its own commit"
    assert {**after_merge, "commit_sha": ""} == {**direct, "commit_sha": ""}


# --- the guard --------------------------------------------------------------

def guard(world, build="success", pin="success", pins="1", event="push", **env):
    return world.run(step("deploy-state-guard", "Fail loudly when images were pushed but not pinned")["run"],
                     **{"BUILD_RESULT": build, "PIN_RESULT": pin, "PINS_WRITTEN": pins, "PIN_COMMIT": "", "PIN_STATE": "",
                        "PIN_BRANCH": "", "PUSH_REFUSAL": "", "PR_STATE": "", "PR_URL": "", "GITHUB_EVENT_NAME": event, **env})


@pytest.mark.parametrize("build,pin,pins,passes", [
    ("skipped", "skipped", "", True), ("cancelled", "cancelled", "", True),
    ("success", "success", "1", True), ("failure", "success", "1", True),
    ("success", "success", "0", False), ("success", "failure", "1", False),
    ("success", "cancelled", "", False), ("success", "skipped", "", False),
    ("failure", "success", "0", False), ("failure", "failure", "", False),
])
def test_the_guards_truth_table_for_direct_pins(world, build, pin, pins, passes):
    result = guard(world, build, pin, pins)

    assert (result.returncode == 0) is passes, result.said
    if not passes:
        assert "rerun the failed jobs" in result.stdout


def test_after_a_refusal_by_rule_the_guard_does_not_advise_a_rerun(world):
    result = guard(world, pin="failure", PUSH_REFUSAL="protected")

    assert result.returncode == 1
    assert "gh run rerun" not in result.stdout
    assert "pin_mode: pull-request" in result.stdout


@pytest.mark.parametrize("state,event,passes", [
    ("opened", "push", True), ("opened", "workflow_dispatch", True),
    ("link", "workflow_dispatch", True), ("link", "push", False), ("", "push", False),
])
def test_a_proposed_pin_is_never_reported_as_deployed(world, state, event, passes):
    result = guard(world, event=event, PIN_STATE="proposed", PIN_BRANCH="ci/pin-x", PR_STATE=state,
                   PR_URL=OPEN_URL if state else "")

    assert (result.returncode == 0) is passes, result.said
    assert ("::warning title=Not deployed yet" in result.stdout) is passes
    assert "PREVIOUS build" in result.stdout
    assert "deployed digest matches" not in result.stdout
    assert (OPEN_URL if state else "ci/pin-x") in result.stdout


@pytest.mark.parametrize("event", ["workflow_dispatch", "push"])
def test_the_link_survives_the_trip_through_an_annotation(world, event):
    """GitHub decodes %0A in a message: pliego run 51259181695 showed half a link."""
    link = open_pull_request(world, NOT_PERMITTED).outputs["url"]
    assert "%0A" in link

    result = guard(world, event=event, PIN_STATE="proposed", PIN_BRANCH="ci/pin-x", PR_STATE="link", PR_URL=link)

    message = next(line for line in result.stdout.splitlines() if line.startswith("::") and "Open it: " in line)
    shown = message.replace("%0D", "\r").replace("%0A", "\n").replace("%25", "%")  # as the runner does
    assert shown.endswith(f"Open it: {link}")

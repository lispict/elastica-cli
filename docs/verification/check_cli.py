"""Run from the repository root: python3 docs/verification/check_cli.py /path/to/ela"""
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

if not __debug__:
    raise RuntimeError("Run without -O")
tool = Path(sys.argv[1]).resolve(strict=True)
revision = "a" * 40  # Deliberately not a commit in this temporary repository.
runs = 0


def snapshot():
    # Include directories, ignored files, HEAD, Git objects and the index.
    return {str(p.relative_to(root)): hashlib.sha256(p.read_bytes()).digest()
            if p.is_file() else None for p in root.rglob("*")}


def run(args, status=0, stream="out", *, label=None):
    global runs
    before = snapshot()
    result = subprocess.run([tool, *args.split()], cwd=root, capture_output=True)
    assert before == snapshot(), args
    assert result.returncode == status, (args, result)
    if stream == "usage":
        assert not result.stdout and result.stderr.startswith(b"Usage:"), result
    elif stream == "err":
        assert not result.stdout, result
        payload = json.loads(result.stderr)
    else:
        assert not result.stderr, result
        payload = result.stdout.decode() if stream == "text" else json.loads(result.stdout)
    if label is None:
        runs += 1
        label = runs
    print(label, args, status, stream)
    if stream != "usage":
        return payload


def issue(state, outcome="accepted"):
    active.write_text(f"""---
id: I
kind: change_request
status: {state}
targets: [S, T]
decisions:
  - key: first
    targets: [S]
    revision: {revision}
    scope: only S
    outcome: {outcome}
    reason: synthetic example
---
# Example
""", encoding="utf-8")


with tempfile.TemporaryDirectory() as name:
    root = Path(name)
    subprocess.run(["git", "init", "-q", "."], cwd=root, check=True)
    for path in ("PROJECT.md", "docs/metamodel/model.yaml", "docs/metamodel/domains.yaml"):
        (root / path).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(path, root / path)
    header = root / "PROJECT.md"
    header.write_text(header.read_text(encoding="utf-8").split("\n---\n", 1)[0] + "\n---\n", encoding="utf-8")
    shutil.copytree("elastica", root / "elastica")
    spec = root / "docs/specs/cli/sample.md"
    spec.parent.mkdir(parents=True)
    spec.write_text("""# sample

## Action

```yaml
id: S
kind: function
domain: cli
decision: proposed
```

## Check

```yaml
id: T
kind: criterion
domain: cli
decision: proposed
relationships: [{type: specifies, target: S}]
```

[Action](sample.md#action "specifies:S")
""", encoding="utf-8")
    expected_warnings = None
    for mode in ["check .", "check . --details", "check . --project"]:
        data = run(mode)
        assert data["relations"] == 1, data
        if expected_warnings is None:
            expected_warnings = data["warnings"]
            assert [w["code"] for w in expected_warnings] == ["DUPLICATE_RELATION"], data
        assert data["warnings"] == expected_warnings, data
        assert ("graph" in data) == mode.endswith("--details")
    assert run("issues .") == []
    assert run("history . S") == run("history . UNKNOWN") == []
    run("issues . --details", 2, "usage")
    active = root / "docs/issues/I.md"
    active.parent.mkdir()
    issue("discussing")
    listed_issue = run("issues .")[0]
    assert listed_issue["id"] == "I"
    assert run("history . I", label="history-open-by-issue") == [listed_issue]
    assert run("history . S", label="history-open-by-target") == [listed_issue]
    # An unrelated inheritance error stops even valid read requests.
    full_reads = ["check . --project", "issues .", "history . I", "review . I first " + revision]
    for mode in full_reads:
        run(mode, label="preflight-valid-" + mode.split()[1][2:])
    project_text = header.read_text(encoding="utf-8")
    target = "target: 20261212-194006-62MK13VJYF"
    assert project_text.count(target) == 1
    header.write_text(project_text.replace(target, target + "-typo", 1), encoding="utf-8")
    for mode in full_reads:
        result = run(mode, 1, "err", label="preflight-unrelated-" + mode.split()[1][2:])
        assert result["code"] == "UNKNOWN_RULE", result
    for mode, label in [("check .", "normal"), ("check . --details", "details")]:
        assert run(mode, label="preflight-spec-only-" + label)["relations"] == 1
    header.write_text(project_text, encoding="utf-8")
    archive = "archive I --dry-run"
    blocked = run(archive + " --json", 1)
    assert blocked["result"] == "blocked" and blocked["changes"] == []
    assert blocked["diagnostics"][0]["code"] == "ISSUE_NOT_CLOSED"
    assert "ISSUE_NOT_CLOSED" in run(archive, 1, "text")
    run("archive I", 2, "usage")
    issue("closed", "deferred")
    review = "review . I first "
    assert run(review + revision, 1, "err")["code"] == "NOT_ACCEPTED"
    issue("closed")
    assert run("issues .") == []
    closed_rows = run("history . I")
    assert closed_rows == run("history . S") and len(closed_rows) == 1
    closed_issue = closed_rows[0]
    assert closed_issue == {**listed_issue, "status": "closed"}
    assert closed_issue["decisions"][0]["targets"] == ["S"]
    assert run(review + revision)["targets"] == ["S"]
    assert run(review + "b" * 40, 1, "err")["code"] == "REVISION_MISMATCH"
    assert run("review . I missing " + revision, 1, "err")["code"] == "MISSING_DECISION"
    assert run("review . X first " + revision, 1, "err")["code"] == "UNKNOWN_ISSUE"
    planned = run(archive + " --json")
    assert planned["result"] == "planned" and planned["changes"] == [], planned
    assert set(planned["checks"].values()) == {"passed"}
    assert "planned" in run(archive, 0, "text")
    (root / ".gitignore").write_text("docs/archive/\n", encoding="utf-8")
    subprocess.run(["git", "check-ignore", "-q", planned["to"]], cwd=root, check=True)
    ignored = run(archive + " --json", 1)
    assert ignored["result"] == "blocked" and ignored["changes"] == []
    assert ignored["diagnostics"][0]["code"] == "DESTINATION_IGNORED"
    (root / ".gitignore").unlink()
    older = root / "docs/archive/issues/2020/O.md"
    older.parent.mkdir(parents=True)
    older.write_text("---\nid: O\nkind: change_request\nstatus: closed\ntargets: [S]\n---\n[old](../../../issues/I.md)\n", encoding="utf-8")
    warning = run(archive + " --json")
    detail = warning["warnings"][0]
    assert detail["target_id"] == "I" and detail["target_path"] == planned["to"]
    assert detail["location"]["file"] == "docs/archive/issues/2020/O.md"
    assert warning["result"] == "planned" and warning["warnings"][0]["code"] == "ARCHIVE_LINK_CHANGE" and not warning["changes"], warning
    active.rename(older.parent / active.name)
    archived = run(archive + " --json")
    assert archived["result"] == "already_archived" and not archived["changes"]
    assert archived["from"] == archived["to"] == "docs/archive/issues/2020/I.md"
    assert archived["checks"]["links"] == archived["checks"]["history"] == "not_run"
    moved_issue = {**closed_issue, "path": "docs/archive/issues/2020/I.md"}
    assert run("history . I", label="history-archived-by-issue") == [moved_issue]
    by_target = run("history . S")
    assert {row["id"] for row in by_target} == {"I", "O"} and len(by_target) == 2
    assert [row for row in by_target if row["id"] == "I"] == [moved_issue]
    assert run("issues .") == []
    # No dependency on the actual Git history of the caller.
    previous = older.parent / "I.md"
    original = previous.read_text(encoding="utf-8")
    ledger = root / "retired-ids.txt"
    ledger.write_text("old\n", encoding="utf-8")
    previous.write_text(original.replace("targets: [S, T]", "targets: [S, T, old]").replace(
        "targets: [S]", "targets: [old]").replace("decisions:", f"""retirements:
  - {{id: old, reason: merged, retired_at: '2026-12-13T00:00:00Z', revision: {revision}, replaced_by: [S]}}
decisions:"""), encoding="utf-8")
    assert run(review + revision, 1, "err")["code"] == "RETIRED_TARGET"
    previous.write_text(original, encoding="utf-8")
    ledger.unlink()
    (root / "docs/metamodel/domains.yaml").unlink()
    for mode in ["check .", "issues .", review + revision]:
        assert run(mode, 1, "err")["code"]
    run(". --project", 2, "usage", label="syntax-legacy-project")
    run("check . --project --details", 2, "usage", label="syntax-exclusive-flags")
    help_text = run("--help", 0, "text", label="syntax-help")
    assert "ela check" in help_text and "ela archive" in help_text
print(f"{runs} numbered cases and named checks passed; temporary project unchanged by each invocation")

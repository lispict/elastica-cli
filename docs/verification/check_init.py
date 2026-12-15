"""Run from the repository root: python3 docs/verification/check_init.py /path/to/ela"""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

if not __debug__:
    raise RuntimeError("Run without -O")
tool = Path(sys.argv[1]).resolve(strict=True)
env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1", GIT_ALLOW_PROTOCOL="")


def git(*args):
    return subprocess.check_output(
        ["git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", *args],
        cwd=source, env=env, text=True).strip()


def commit():
    git("add", "-f", "elastica")
    git("commit", "-qm", "fixture")
    return git("rev-parse", "HEAD")


def snapshot(root):
    # Do not open a symlink, even if the target exists.
    def entry(p):
        if p.is_symlink():
            return ("link", os.readlink(p))
        return p.read_bytes() if p.is_file() else None
    return {p.relative_to(root): entry(p) for p in root.rglob("*")}


def invoke(*args, status=0, code=None, install=False, stdout=subprocess.PIPE, binary=tool):
    before = snapshot(dest)
    result = subprocess.run([binary, *args], cwd=dest, env=env, stdout=stdout,
                            stderr=subprocess.PIPE, text=True, timeout=30)
    if not install:
        assert snapshot(dest) == before, args
    assert result.returncode == status, result
    if status:
        assert not result.stdout, result
        if code:
            assert json.loads(result.stderr)["code"] == code, result
        else:
            assert result.stderr.startswith("Usage:"), result
    else:
        assert not result.stderr, result
    return result.stdout


def install(revision, expected, *flags):
    before = snapshot(dest)
    prompt = invoke(*init, *flags, install=True)
    assert len(prompt.splitlines()) == 1 and "PROJECT.md" in prompt and "docs" in prompt, prompt
    project = (dest / "PROJECT.md").read_bytes()
    assert revision.encode() in project and project.count(b"target:") == 8, project
    assert snapshot(dest) == {**before, **expected, Path("PROJECT.md"): project}
    invoke(*init, status=1, code="INIT_CONFLICT")


with tempfile.TemporaryDirectory() as name:
    source = Path(name) / "shared rules"
    source.mkdir()
    shutil.copytree("elastica", source / "elastica")
    expected = snapshot(source)
    assert sum(isinstance(v, bytes) for v in expected.values()) == 12
    git("init", "-q", "--template=")
    (source / "elastica/unrelated.md").write_bytes(b"do not copy")
    old = commit()
    rule = Path("elastica/radix/issue.md")
    current = expected[rule] + b"\n<!-- committed change -->\n"
    (source / rule).write_bytes(current)
    head = commit()
    (source / rule).write_bytes(b"dirty working tree")
    original = snapshot(source)

    dest = Path(name) / "existing project"
    dest.mkdir()
    init = ("init", "--from", str(source))
    for args in [("--help",), ("init", "--help")]:
        help_text = invoke(*args)
        assert "init" in help_text and "--from" in help_text and "--revision" in help_text
    invoke("init", status=2)
    invoke(*init, "--revision", old[:8], status=2)
    invoke(*init, "--revision", git("rev-parse", "HEAD^{tree}"), status=1, code="INIT_SOURCE")
    if os.name == "posix":
        alias = Path(name) / "check-refs"
        alias.symlink_to(tool)
        canonical = invoke("--help")
        assert invoke("--help", binary=alias) == canonical and "ela init" in canonical

    shutil.copytree("docs/metamodel", dest / "docs/metamodel")
    (dest / "docs/notes").mkdir()
    (dest / "docs/notes/keep.md").write_bytes(b"unchanged")
    (dest / "AGENTS.md").write_bytes(b"unchanged")
    with open(os.devnull, "rb") as readonly:
        invoke(*init, stdout=readonly, status=1, code="IO_ERROR")
    if os.name == "posix":
        reader, writer = os.pipe()
        os.close(reader)
        with os.fdopen(writer, "wb") as broken:
            invoke(*init, stdout=broken, status=1, code="IO_ERROR")
    install(old, expected, "--revision", old)
    spec = dest / "docs/specs/cli/sample.md"
    spec.parent.mkdir(parents=True)
    spec.write_text("# sample\n\n## Action\n\n```yaml\nid: S\nkind: function\n"
                    "domain: cli\ndecision: proposed\n```\n", encoding="utf-8")
    assert json.loads(invoke("check", ".", "--project"))["relations"] == 0

    dest = Path(name) / "empty"
    dest.mkdir()
    install(head, {**expected, rule: current})
    assert snapshot(source) == original

    for path in ["elastica", "PROJECT.md"]:
        for kind in ["file", "directory", "dangling"]:
            dest = Path(name) / (path + "-" + kind)
            dest.mkdir()
            existing = dest / path
            if kind == "dangling":
                existing.symlink_to("missing")
            elif kind == "directory":
                existing.mkdir()
            else:
                existing.write_bytes(b"")
            invoke(*init, status=1, code="INIT_CONFLICT")

    dest = Path(name) / "bad-source"
    dest.mkdir()
    (source / rule).unlink()
    commit()
    invoke(*init, status=1, code="INIT_SOURCE")
    (source / rule).symlink_to("review.md")
    commit()
    invoke(*init, status=1, code="INIT_SOURCE")

print("init: pinned and HEAD installs, project check, help, conflicts and failures passed")

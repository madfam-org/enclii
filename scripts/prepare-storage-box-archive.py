#!/usr/bin/env python3
"""Build a deterministic private batch in memory. Default output is metadata only."""
import argparse
import datetime
import hashlib
import io
import json
import os
from pathlib import Path
import re
import stat
import sys
import tarfile

LIMIT = 80 * 1024 * 1024
INDEX = "SHA256SUMS"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def read_regular(root, name, limit):
    fd = os.open(root / name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as source:
        info = os.fstat(fd)
        require(stat.S_ISREG(info.st_mode) and 0 < info.st_size <= limit, "invalid file or size")
        data = source.read(limit + 1)
        require(len(data) == info.st_size, "file changed during read")
        return data


def prepare(root, date):
    require(datetime.date.fromisoformat(date).isoformat() == date, "expected YYYY-MM-DD")
    require(root.is_dir() and not root.is_symlink(), "expected an archive directory")
    checksums = read_regular(root, INDEX, 8192)
    files = {}
    for line in checksums.decode("ascii").splitlines():
        match = re.fullmatch(r"([a-f0-9]{64})  ([a-zA-Z0-9][a-zA-Z0-9_.-]{0,95})", line)
        require(match, "invalid SHA256SUMS line")
        digest, name = match.groups()
        require(name != INDEX and name not in files, "duplicate or recursive manifest entry")
        files[name] = digest
    require(0 < len(files) <= 32, "expected one to 32 files")
    require({p.name for p in root.iterdir()} == {*files, INDEX}, "unexpected or missing files")
    packet = io.BytesIO()
    with tarfile.open(fileobj=packet, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        for name in [*sorted(files), INDEX]:
            payload = checksums if name == INDEX else read_regular(root, name, LIMIT - packet.tell())
            if name != INDEX:
                require(hashlib.sha256(payload).hexdigest() == files[name], "checksum mismatch")
            header = tarfile.TarInfo(name)
            header.size = len(payload)
            header.mode = 0o600
            archive.addfile(header, io.BytesIO(payload))
    require(packet.tell() <= LIMIT, "batch exceeds the size limit")
    return {
        "batch": date, "files": len(files), "bytes": packet.tell(),
        "manifest_sha256": hashlib.sha256(checksums).hexdigest(),
        "packet_sha256": hashlib.sha256(packet.getbuffer()).hexdigest(),
    }, packet


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--batch", required=True, help="UTC date for this batch, YYYY-MM-DD")
    parser.add_argument("--emit-reviewed", metavar="PACKET_SHA256",
                        help="send only an exact reviewed batch to a private stdin pipe")
    args = parser.parse_args()
    try:
        plan, packet = prepare(args.directory, args.batch)
        if args.emit_reviewed is None:
            print(json.dumps(plan, sort_keys=True))
        else:
            require(plan["packet_sha256"] == args.emit_reviewed, "the reviewed packet changed")
            require(stat.S_ISFIFO(os.fstat(sys.stdout.fileno()).st_mode), "a pipe is required for private bytes")
            sys.stdout.buffer.write(packet.getbuffer())
    except (OSError, ValueError, tarfile.TarError) as err:
        parser.exit(1, f"Archive preparation failed ({type(err).__name__}). Check the plan and inputs.\n")


if __name__ == "__main__":
    main()

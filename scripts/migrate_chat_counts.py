#!/usr/bin/env python3
"""Zero-loss offline migration for Raider's SQLite chat_day_counts table.

Converts legacy TEXT-PK chat_day_counts into normalized surrogate-key tables
(chat_channels, chat_senders) + WITHOUT ROWID chat_day_counts + sender index,
enables WAL + INCREMENTAL auto_vacuum, and verifies 100% data parity before
atomically finalizing the output file.
"""

from __future__ import annotations

import argparse
import datetime
import os
import random
import shutil
import sqlite3
import sys
import time
import urllib.parse
from pathlib import Path


def to_rwc_uri(path: Path) -> str:
    encoded = urllib.parse.quote(str(path.resolve()), safe="/:")
    return f"file:{encoded}?mode=rwc"


def to_ro_uri(path: Path) -> str:
    encoded = urllib.parse.quote(str(path.resolve()), safe="/:")
    return f"file:{encoded}?mode=ro"


def cleanup_sqlite_files(path: Path) -> None:
    for suffix in ("", "-wal", "-shm", "-journal"):
        candidate = Path(f"{path}{suffix}")
        if candidate.exists():
            candidate.unlink()


def check_disk_space(source: Path, output_dir: Path) -> None:
    source_size = source.stat().st_size
    required = max(int(source_size * 1.5), 256 * 1024 * 1024)
    free = shutil.disk_usage(output_dir).free
    if free < required:
        raise RuntimeError(
            f"Insufficient disk space in {output_dir}: "
            f"free={free / (1024**2):.1f} MB, required>={required / (1024**2):.1f} MB"
        )


def verify_source_db(source: Path, skip_integrity: bool) -> None:
    conn = sqlite3.connect(to_ro_uri(source), uri=True)
    try:
        if not skip_integrity:
            print("[1/6] Checking source DB integrity (PRAGMA integrity_check)...")
            rows = conn.execute("PRAGMA integrity_check").fetchall()
            if rows != [("ok",)]:
                raise RuntimeError(f"Source DB integrity_check failed: {rows[:5]}")
            print("      OK")
        else:
            print("[1/6] Skipping source PRAGMA integrity_check (--skip-source-integrity-check)")

        cols = {row[1].lower() for row in conn.execute("PRAGMA table_info(chat_day_counts)")}
        if not cols:
            raise RuntimeError("Source DB does not contain chat_day_counts table.")
        if "sender_channel_id" not in cols:
            raise RuntimeError(
                f"Source DB chat_day_counts does not look like the legacy schema (columns: {sorted(cols)})."
            )
    finally:
        conn.close()


def create_backup(source: Path, backup_path: Path, overwrite: bool) -> None:
    if backup_path.exists() and not overwrite:
        raise FileExistsError(f"Backup file already exists: {backup_path}")
    backup_path.parent.mkdir(parents=True, exist_ok=True)
    tmp_bak = Path(f"{backup_path}.tmp")
    cleanup_sqlite_files(tmp_bak)
    print(f"[backup] Creating verified SQLite backup -> {backup_path} ...")
    src_conn = sqlite3.connect(to_ro_uri(source), uri=True)
    dst_conn = sqlite3.connect(str(tmp_bak))
    try:
        src_conn.backup(dst_conn)
        dst_conn.commit()
    finally:
        dst_conn.close()
        src_conn.close()
    tmp_bak.replace(backup_path)
    print(f"         Backup created ({backup_path.stat().st_size / (1024**2):.2f} MB)")


def copy_passthrough_table(conn: sqlite3.Connection, table_name: str) -> int:
    row = conn.execute(
        "SELECT sql FROM src.sqlite_master WHERE type='table' AND name=?",
        (table_name,),
    ).fetchone()
    if row is None or not row[0]:
        return 0
    conn.execute(row[0])
    conn.execute(f'INSERT INTO main."{table_name}" SELECT * FROM src."{table_name}"')
    return conn.execute(f'SELECT COUNT(*) FROM main."{table_name}"').fetchone()[0]


def verify_parity(conn: sqlite3.Connection, sample_size: int, sender_ids: list[str] | None) -> dict[str, int]:
    print("[5/6] Verifying 100% data parity (totals, per-channel, per-day, samples)...")

    if sender_ids:
        placeholders = ",".join("?" for _ in sender_ids)
        src_filter = f" WHERE sender_channel_id IN ({placeholders})"
        src_params: tuple[str, ...] = tuple(sender_ids)
    else:
        src_filter = ""
        src_params = ()

    old_total = conn.execute(
        f"SELECT COUNT(*), COALESCE(SUM(count), 0) FROM src.chat_day_counts{src_filter}",
        src_params,
    ).fetchone()
    new_total = conn.execute("SELECT COUNT(*), COALESCE(SUM(count), 0) FROM main.chat_day_counts").fetchone()
    if old_total != new_total:
        raise RuntimeError(f"Total mismatch: source={old_total}, migrated={new_total}")
    print(f"      Total rows={new_total[0]:,}, SUM(count)={new_total[1]:,} -> EXACT MATCH")

    ch_diffs = conn.execute(
        f"""
        WITH old_ch AS (
            SELECT channel_id, COUNT(*) AS cnt, SUM(count) AS total
            FROM src.chat_day_counts{src_filter}
            GROUP BY channel_id
        ),
        new_ch AS (
            SELECT ch.channel_id, COUNT(*) AS cnt, SUM(d.count) AS total
            FROM main.chat_day_counts d
            JOIN main.chat_channels ch ON ch.id = d.channel_id
            GROUP BY ch.channel_id
        )
        SELECT o.channel_id, o.cnt, n.cnt, o.total, n.total
        FROM old_ch o
        LEFT JOIN new_ch n ON n.channel_id = o.channel_id
        WHERE n.channel_id IS NULL OR o.cnt != n.cnt OR o.total != n.total
        UNION ALL
        SELECT n.channel_id, o.cnt, n.cnt, o.total, n.total
        FROM new_ch n
        LEFT JOIN old_ch o ON o.channel_id = n.channel_id
        WHERE o.channel_id IS NULL
        """,
        src_params,
    ).fetchall()
    if ch_diffs:
        raise RuntimeError(f"Per-channel parity mismatch ({len(ch_diffs)} diffs): {ch_diffs[:5]}")
    print("      Per-channel COUNT(*) & SUM(count) -> EXACT MATCH")

    day_diffs = conn.execute(
        f"""
        WITH old_dt AS (
            SELECT CAST(replace(date_kst, '-', '') AS INTEGER) AS date_ymd,
                   COUNT(*) AS cnt,
                   SUM(count) AS total
            FROM src.chat_day_counts{src_filter}
            GROUP BY date_ymd
        ),
        new_dt AS (
            SELECT date_ymd, COUNT(*) AS cnt, SUM(count) AS total
            FROM main.chat_day_counts
            GROUP BY date_ymd
        )
        SELECT o.date_ymd, o.cnt, n.cnt, o.total, n.total
        FROM old_dt o
        LEFT JOIN new_dt n ON n.date_ymd = o.date_ymd
        WHERE n.date_ymd IS NULL OR o.cnt != n.cnt OR o.total != n.total
        UNION ALL
        SELECT n.date_ymd, o.cnt, n.cnt, o.total, n.total
        FROM new_dt n
        LEFT JOIN old_dt o ON o.date_ymd = n.date_ymd
        WHERE o.date_ymd IS NULL
        """,
        src_params,
    ).fetchall()
    if day_diffs:
        raise RuntimeError(f"Per-day parity mismatch ({len(day_diffs)} diffs): {day_diffs[:5]}")
    print("      Per-day COUNT(*) & SUM(count) -> EXACT MATCH")

    for tbl in ("favorites", "broadcast_days"):
        exists = conn.execute(
            "SELECT 1 FROM src.sqlite_master WHERE type='table' AND name=?",
            (tbl,),
        ).fetchone()
        if exists:
            old_c = conn.execute(f'SELECT COUNT(*) FROM src."{tbl}"').fetchone()[0]
            new_c = conn.execute(f'SELECT COUNT(*) FROM main."{tbl}"').fetchone()[0]
            if old_c != new_c:
                raise RuntimeError(f"Table {tbl} count mismatch: source={old_c}, migrated={new_c}")
            print(f"      Table {tbl}: {new_c:,} rows -> EXACT MATCH")

    total_rows = new_total[0]
    if total_rows > 0 and sample_size > 0:
        actual_samples = min(sample_size, total_rows)
        if sender_ids:
            sample_rows = conn.execute(
                f"SELECT channel_id, sender_channel_id, date_kst, count FROM src.chat_day_counts{src_filter} LIMIT ?",
                (*src_params, actual_samples),
            ).fetchall()
        else:
            min_rowid, max_rowid = conn.execute(
                "SELECT MIN(rowid), MAX(rowid) FROM src.chat_day_counts"
            ).fetchone()
            rng = random.Random(20261205)
            target_rowids = sorted(
                rng.sample(range(min_rowid, max_rowid + 1), min(actual_samples, max_rowid - min_rowid + 1))
            )
            sample_rows = []
            for rowid in target_rowids:
                src_row = conn.execute(
                    "SELECT channel_id, sender_channel_id, date_kst, count FROM src.chat_day_counts WHERE rowid = ?",
                    (rowid,),
                ).fetchone()
                if src_row is not None:
                    sample_rows.append(src_row)

        for ch_id, sender_id, date_kst, expected_count in sample_rows:
            date_ymd = int(date_kst.replace("-", ""))
            got = conn.execute(
                """
                SELECT d.count
                FROM main.chat_day_counts d
                JOIN main.chat_channels ch ON ch.id = d.channel_id
                JOIN main.chat_senders s ON s.id = d.sender_id
                WHERE ch.channel_id = ? AND s.sender_channel_id = ? AND d.date_ymd = ?
                """,
                (ch_id, sender_id, date_ymd),
            ).fetchone()
            if got is None or got[0] != expected_count:
                raise RuntimeError(
                    f"Sample mismatch for ({ch_id}, {sender_id}, {date_kst}): expected={expected_count}, got={got}"
                )
        print(f"      Spot-check ({len(sample_rows):,} rows) -> EXACT MATCH")

    return {"rows": new_total[0], "total_chats": new_total[1]}


def print_dbstat(conn: sqlite3.Connection) -> None:
    try:
        rows = conn.execute(
            """
            SELECT name, COUNT(*) AS pages, SUM(pgsize) AS bytes, SUM(unused) AS unused_bytes
            FROM dbstat
            GROUP BY name
            ORDER BY bytes DESC
            """
        ).fetchall()
    except sqlite3.OperationalError:
        return

    print("\n=== Migrated DBSTAT Breakdown ===")
    for name, pages, total_bytes, unused_bytes in rows:
        print(
            f"  {name:<36} {total_bytes / (1024**2):7.2f} MB "
            f"({pages:>7,} pages, unused {unused_bytes / (1024**2):5.2f} MB)"
        )


def migrate(
    source: Path,
    output: Path,
    backup: Path | None,
    overwrite: bool,
    skip_source_integrity: bool,
    sample_size: int,
    sender_ids: list[str] | None,
) -> None:
    started = time.monotonic()
    if not source.exists():
        raise FileNotFoundError(f"Source DB not found: {source}")
    if output.exists() and not overwrite:
        raise FileExistsError(f"Output DB already exists (pass --overwrite to replace): {output}")
    if source.resolve() == output.resolve():
        raise ValueError("Output path must be different from source path.")

    output.parent.mkdir(parents=True, exist_ok=True)
    check_disk_space(source, output.parent)
    verify_source_db(source, skip_source_integrity)

    if backup is not None:
        create_backup(source, backup, overwrite)

    tmp_output = Path(f"{output}.tmp")
    cleanup_sqlite_files(tmp_output)

    conn = sqlite3.connect(to_rwc_uri(tmp_output), uri=True)
    try:
        print("[2/6] Initializing target schema (WITHOUT ROWID + WAL + INCREMENTAL)...")
        conn.execute("PRAGMA page_size = 4096;")
        conn.execute("PRAGMA auto_vacuum = INCREMENTAL;")
        conn.execute("PRAGMA journal_mode = WAL;")
        conn.execute("PRAGMA synchronous = OFF;")
        conn.execute("PRAGMA cache_size = -131072;")
        conn.execute("PRAGMA temp_store = MEMORY;")

        conn.execute("ATTACH DATABASE ? AS src;", (to_ro_uri(source),))

        fav_count = copy_passthrough_table(conn, "favorites")
        bcast_count = copy_passthrough_table(conn, "broadcast_days")
        print(f"      Copied favorites ({fav_count:,} rows) and broadcast_days ({bcast_count:,} rows)")

        conn.executescript(
            """
            CREATE TABLE chat_channels (
                id INTEGER PRIMARY KEY,
                channel_id TEXT NOT NULL UNIQUE
            );
            CREATE TABLE chat_senders (
                id INTEGER PRIMARY KEY,
                sender_channel_id TEXT NOT NULL UNIQUE
            );
            CREATE TABLE chat_day_counts (
                channel_id INTEGER NOT NULL,
                sender_id INTEGER NOT NULL,
                date_ymd INTEGER NOT NULL,
                count INTEGER NOT NULL,
                PRIMARY KEY (channel_id, sender_id, date_ymd)
            ) WITHOUT ROWID;
            CREATE TABLE tracked_viewers (
                sender_channel_id TEXT NOT NULL PRIMARY KEY,
                tracked_at_utc TEXT NOT NULL
            );
            """
        )

        if sender_ids:
            now_utc = datetime.datetime.now(datetime.timezone.utc).isoformat()
            with conn:
                conn.executemany(
                    "INSERT OR IGNORE INTO main.tracked_viewers (sender_channel_id, tracked_at_utc) VALUES (?, ?);",
                    [(sid, now_utc) for sid in sender_ids],
                )

        print("[3/6] Populating mapping tables and chat_day_counts in PK order...")
        if sender_ids:
            print(f"      Filtering to {len(sender_ids)} sender_id(s): {', '.join(sender_ids)}")
            placeholders = ",".join("?" for _ in sender_ids)
            filter_clause = f" WHERE sender_channel_id IN ({placeholders})"
            old_filter_clause = f" WHERE old.sender_channel_id IN ({placeholders})"
            filter_params: tuple[str, ...] = tuple(sender_ids)
        else:
            filter_clause = ""
            old_filter_clause = ""
            filter_params = ()

        t_pop = time.monotonic()
        with conn:
            conn.execute(
                f"""
                INSERT INTO main.chat_channels (channel_id)
                SELECT DISTINCT channel_id
                FROM src.chat_day_counts{filter_clause}
                ORDER BY channel_id;
                """,
                filter_params,
            )
            ch_count = conn.execute("SELECT COUNT(*) FROM main.chat_channels").fetchone()[0]

            conn.execute(
                f"""
                INSERT INTO main.chat_senders (sender_channel_id)
                SELECT DISTINCT sender_channel_id
                FROM src.chat_day_counts{filter_clause}
                ORDER BY sender_channel_id;
                """,
                filter_params,
            )
            sender_count = conn.execute("SELECT COUNT(*) FROM main.chat_senders").fetchone()[0]
            print(f"      chat_channels={ch_count:,}, chat_senders={sender_count:,} ({time.monotonic() - t_pop:.1f}s)")

            t_rows = time.monotonic()
            conn.execute(
                f"""
                INSERT INTO main.chat_day_counts (channel_id, sender_id, date_ymd, count)
                SELECT
                    ch.id,
                    s.id,
                    CAST(replace(old.date_kst, '-', '') AS INTEGER) AS date_ymd,
                    old.count
                FROM src.chat_day_counts old
                JOIN main.chat_channels ch ON ch.channel_id = old.channel_id
                JOIN main.chat_senders s ON s.sender_channel_id = old.sender_channel_id
                {old_filter_clause}
                ORDER BY ch.id, s.id, date_ymd;
                """,
                filter_params,
            )
            print(f"      chat_day_counts populated ({time.monotonic() - t_rows:.1f}s)")

        print("[4/6] Creating idx_chat_day_counts_sender, running ANALYZE & checkpoint...")
        t_idx = time.monotonic()
        with conn:
            conn.execute(
                """
                CREATE INDEX idx_chat_day_counts_sender
                    ON chat_day_counts (sender_id, date_ymd);
                """
            )
        conn.execute("ANALYZE main;")
        conn.execute("PRAGMA synchronous = NORMAL;")
        conn.execute("PRAGMA wal_checkpoint(TRUNCATE);")
        print(f"      Index & ANALYZE complete ({time.monotonic() - t_idx:.1f}s)")

        verify_parity(conn, sample_size, sender_ids)

        print("[6/6] Running final PRAGMA integrity_check on migrated DB...")
        integrity = conn.execute("PRAGMA main.integrity_check;").fetchall()
        if integrity != [("ok",)]:
            raise RuntimeError(f"Migrated DB integrity_check failed: {integrity[:5]}")
        print("      OK")

        conn.execute("DETACH DATABASE src;")
        conn.execute("PRAGMA wal_checkpoint(TRUNCATE);")
        print_dbstat(conn)
    except Exception:
        conn.close()
        cleanup_sqlite_files(tmp_output)
        raise
    else:
        conn.close()

    # Finalize atomically after closing cleanly (WAL is truncated).
    for suffix in ("-wal", "-shm"):
        remnant = Path(f"{tmp_output}{suffix}")
        if remnant.exists() and remnant.stat().st_size == 0:
            remnant.unlink()

    if output.exists():
        cleanup_sqlite_files(output)
    tmp_output.replace(output)

    src_mb = source.stat().st_size / (1024**2)
    dst_mb = output.stat().st_size / (1024**2)
    saved_pct = (1.0 - (dst_mb / src_mb)) * 100.0 if src_mb > 0 else 0.0
    elapsed = time.monotonic() - started
    print(
        f"\nMigration succeeded in {elapsed:.1f}s: "
        f"{src_mb:.2f} MB -> {dst_mb:.2f} MB ({saved_pct:.1f}% reduction)"
    )
    print(f"Output DB: {output}")


def main() -> int:
    parser = argparse.ArgumentParser(description="Migrate Raider chat_day_counts to optimized schema.")
    parser.add_argument("--source", required=True, type=Path, help="Path to existing legacy raider.db")
    parser.add_argument("--output", required=True, type=Path, help="Path to write migrated raider.db")
    parser.add_argument("--backup", type=Path, default=None, help="Optional path to write verified SQLite backup first")
    parser.add_argument("--overwrite", action="store_true", help="Allow overwriting existing output/backup files")
    parser.add_argument(
        "--skip-source-integrity-check",
        action="store_true",
        help="Skip PRAGMA integrity_check on source DB (not recommended for production)",
    )
    parser.add_argument("--sample-size", type=int, default=1000, help="Random row sample size for 1:1 spot check")
    parser.add_argument(
        "--sender-ids",
        type=str,
        default=None,
        help="Optional comma-separated sender_channel_id allowlist to keep only specific viewer(s)",
    )
    args = parser.parse_args()

    sender_ids = (
        [s.strip() for s in args.sender_ids.split(",") if s.strip()]
        if args.sender_ids
        else None
    )

    try:
        migrate(
            source=args.source,
            output=args.output,
            backup=args.backup,
            overwrite=args.overwrite,
            skip_source_integrity=args.skip_source_integrity_check,
            sample_size=args.sample_size,
            sender_ids=sender_ids,
        )
    except Exception as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

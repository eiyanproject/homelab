"""A database call for the Testcontainers example (HOME-17)."""

from typing import Any


def count_rows(conn: Any, table: str) -> int:
    """Rows in table. The name is checked, never interpolated from input."""
    if not table.isidentifier():
        raise ValueError("bad table name")
    query = "SELECT count(*) FROM " + table  # nosemgrep: checked identifier above
    with conn.cursor() as cur:
        cur.execute(query)
        row = cur.fetchone()
    return int(row[0])

# SPDX-License-Identifier: AGPL-3.0-only
# What every test project answers, see ../lab.sh.
import os
import platform
import ssl
import zoneinfo

import psycopg
import sqlalchemy

HELD = []


def write(name):
    try:
        with open(name, "w") as f:
            f.write("x")
        return "yes"
    except OSError as e:
        return e.strerror.lower()


def read(name):
    try:
        with open(name) as f:
            return f.read().strip()
    except OSError:
        return ""


def question():
    return "SELECT substring_index(current_user(), '@', 1)" if os.environ["DB_CONNECTION"] == "mysql" else "SELECT current_user"


def users():
    """The login of every driver that knows the address, as it is."""
    at = os.environ["DATABASE_URL"]
    if os.environ["DB_CONNECTION"] == "mysql":
        found, engine = [], sqlalchemy.create_engine(at.replace("mysql://", "mysql+pymysql://"))
    else:
        with psycopg.connect(at) as db:
            found = [db.execute(question()).fetchone()[0]]
        engine = sqlalchemy.create_engine(at.replace("postgresql://", "postgresql+psycopg://"))
    with engine.connect() as db:
        found.append(db.execute(sqlalchemy.text(question())).scalar())
    engine.dispose()
    return found


def answer(more_users=(), made=False):
    return {
        "version": read("/app/version.txt"),
        "python": platform.python_version(),
        "users": [*users(), *more_users],
        "made": made,
        "first": read("/proc/1/comm"),
        "uid": os.getuid(),
        "code": write("/app/facts.py"),
        "kept": write("/app/data/x"),
        "worker": read("/app/data/worker"),
        "job": read("/app/data/job"),
        "static": read("/app/staticfiles/shop.css"),
        "port": os.environ["PORT"],
        "zone": zoneinfo.ZoneInfo("Africa/Accra") is not None,
        "roots": len(ssl.create_default_context().get_ca_certs()) > 0,
    }


def hold():
    while True:
        HELD.append(b"x" * (16 << 20))


def ready():
    print("listening\n" + os.environ["DATABASE_URL"])

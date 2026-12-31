# SPDX-License-Identifier: AGPL-3.0-only
from flask import Flask

import facts

app = Flask(__name__)
facts.ready()


@app.get("/")
def home():
    return facts.answer()

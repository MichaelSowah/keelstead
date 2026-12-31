# SPDX-License-Identifier: AGPL-3.0-only
from fastapi import FastAPI

import facts

app = FastAPI()
facts.ready()


@app.get("/")
def home():
    return facts.answer()

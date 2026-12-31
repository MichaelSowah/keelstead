# SPDX-License-Identifier: AGPL-3.0-only
import time

import facts

while True:
    with open("/app/data/worker", "w") as f:
        f.write(facts.read("/app/version.txt"))
    time.sleep(0.1)

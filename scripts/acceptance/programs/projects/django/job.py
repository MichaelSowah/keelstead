# SPDX-License-Identifier: AGPL-3.0-only
import os
import platform

import django

os.environ.setdefault("DJANGO_SETTINGS_MODULE", "mysite.settings")
django.setup()
from shop.models import Made  # noqa: E402

Made.objects.count()
with open("/app/data/job", "w") as f:
    f.write(platform.python_version())

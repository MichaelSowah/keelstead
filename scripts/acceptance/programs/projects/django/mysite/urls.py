# SPDX-License-Identifier: AGPL-3.0-only
from django.db import connection
from django.http import JsonResponse
from django.urls import path

import facts
from shop.models import Made


def home(request):
    with connection.cursor() as db:
        db.execute("SELECT current_user")
        user = db.fetchone()[0]
    return JsonResponse(facts.answer([user], Made._meta.db_table in connection.introspection.table_names() and Made.objects.count() == 0))


urlpatterns = [path("", home), path("hold", lambda request: facts.hold())]

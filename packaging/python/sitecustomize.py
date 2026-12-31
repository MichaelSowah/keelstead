# SPDX-License-Identifier: AGPL-3.0-only
# Python looks for the packages of the site here, and reads their .pth files. It
# reads those only from folders that are named this way, not from PYTHONPATH.
import site

site.addsitedir("/app/python_packages")

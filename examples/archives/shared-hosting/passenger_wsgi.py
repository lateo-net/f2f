"""Passenger entry point for a host that did not write its own.

o2switch regenerates ``passenger_wsgi.py`` (shown as passenger.py in the
panel). Do not treat a local edit as durable: the host copy loads
``wrapper_wsgi.py`` by a relative path, and that file holds the server
start. This copy builds the same path from ``__file__`` so it still works
when Passenger's working directory is not the application root.
"""

import importlib.machinery
import importlib.util
import os
import sys


def load_source(modname, filename):
    """Load ``filename`` as a module and execute it."""
    loader = importlib.machinery.SourceFileLoader(modname, filename)
    spec = importlib.util.spec_from_file_location(modname, filename, loader=loader)
    module = importlib.util.module_from_spec(spec)
    loader.exec_module(module)
    return module


here = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, here)
wsgi = load_source("wsgi", os.path.join(here, "wrapper_wsgi.py"))
application = wsgi.application

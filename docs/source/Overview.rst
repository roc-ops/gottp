Overview
========

GoTTP is a Go module that allows relatively fast performance parsing of semi-structured text data using templates. GoTTP was developed as a Go implementation of the Python TTP library, enabling programmatic access to data produced by CLI of networking devices, but, it can be used to parse any semi-structured text that contains distinctive repetition patterns.

In the simplest case GoTTP takes template text and data that needs to be parsed, returning results structure with extracted information.

Same data can be parsed by several templates producing results accordingly, templates are easy to create and users encouraged to write their own GoTTP templates.

Motivation
----------

While networking devices continue to develop API capabilities, there is a big footprint of legacy and not-so devices in the field, these devices are lacking of any well developed API to retrieve structured data, the closest they can get is SNMP and CLI text output. Moreover, even if some devices have API capable of representing their configuration or state data in the format that can be consumed programmatically, in certain cases, the amount of work that needs to be done to make use of these capabilities outweighs the benefits or value of produced results.

There are a number of tools available to parse text data, but, the author of TTP believes that parsing data is only part of the work flow, where the ultimate goal is to make use of the actual data.

Say we have configuration files and we want to create a report of all IP addresses configured on devices together with VRFs and interface descriptions, report should have csv format. To do that we have (1) collect data from various inputs and maybe sort and prepare it, (2) parse that data, (3) format it in certain way and (4) save it somewhere or pass to other program(s). GoTTP handles steps 2 to 4; pass it the text you collected. In this release it returns or prints the result rather than saving it (`#254 <https://github.com/roc-ops/gottp/issues/254>`_).

Core Functionality
------------------

GoTTP has the same systems as Python TTP:

* **Groups**: define the results hierarchy, and filter and process records.
* **Parsing**: regular expressions built from the template lines.
* **Inputs**: define data sources and map them to groups.
* **Outputs**: format results and send them to a destination.
* **Macros**: inline Starlark (default) or JavaScript functions that process
  matches and records.
* **Lookup tables**: enrich results with data from other tables.
* **Template variables**: values the template can read and set while it runs.
* **Template tags**: several templates in one file.
* **Extend tags**: reuse other templates.

GoTTP adds:

* **Compiled templates**: compile once and parse many times. A
  ``CompiledTemplate`` is immutable and safe for concurrent use.
* **Saved templates**: save a compiled template as gob, JSON or YAML bytes and
  load it later.
* **Compile warnings**: ``GetWarnings()`` reports template problems, such as
  unknown function names and Python TTP functions gottp doesn't support
  (in ``functions=``; the attribute forms don't warn).
* **YANG validation**: check records against a YANG schema with the group
  ``yang`` attribute. See :doc:`YANG Validation`.
* **Source maps and streaming**: ``ParseWithValidation`` can record which input
  lines produced each record, and ``ParseStream`` returns records one at a
  time.
* **Custom Go functions**: add match, group, input, output and macro functions
  written in Go. See :doc:`API reference`.

Compatibility
-------------

GoTTP reads TTP templates and aims to give the same results as Python TTP
0.10.1. Most templates work unchanged, but not all. These are the main gaps:

* Python macros (``-tags python``) don't build in this release
  (`#104 <https://github.com/roc-ops/gottp/issues/104>`_). A ``<macro>``
  without a ``language`` attribute runs as Starlark, which accepts most TTP
  macro code.
* ``_ttp_`` is empty in macros
  (`#206 <https://github.com/roc-ops/gottp/issues/206>`_).
* Group ``lookup`` (`#75 <https://github.com/roc-ops/gottp/issues/75>`_) and
  output ``validate``, ``validate_yangson`` and ``deepdiff``
  (`#80 <https://github.com/roc-ops/gottp/issues/80>`_) are not supported.
* Regexes run on Go's RE2 engine, so backreferences and lookaround are compile
  errors.

There is no command-line tool and no multiprocessing mode; use goroutines
instead. The ``self`` and ``terminal`` returners and most of TTP's output formatters
work; ``jinja2`` and ``n2g`` don't yet (#80), and the ``file`` and ``syslog``
returners and the ``excel`` formatter write nothing in this release
(`#254 <https://github.com/roc-ops/gottp/issues/254>`_). An
``<input>`` tag doesn't load files yet
(`#246 <https://github.com/roc-ops/gottp/issues/246>`_); pass the text to
``Parse``.

See :doc:`Differences from Python TTP` for the full summary.

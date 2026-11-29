Attributes
==========

Input attributes control how input data is loaded and processed.

name
----

``name="string"``

Uniquely identifies input within template. Default value is "Default_Input", the input that is parsed by every top-level group without an ``input=`` attribute (as the input's ``groups=`` allows).

**Example:**

.. code-block:: xml

   <input name="router_config" load="text">
   interface Loopback0
   </input>

groups
------

``groups="group1, group2, ... , groupN"``

Comma-separated string of group names that should be used to parse given input data. Default value is ``all``. Names are matched against top-level groups' names as TTP forms them (``name="/a.b"`` is ``a.b``; a group without a name is ``_anonymous_*``), and only groups without an ``input=`` attribute can be picked. When any group names this input in its ``input=``, those groups parse it and ``groups=`` is ignored. Data added to the same input name through ``AddInput`` (TTP's ``add_input``) adds ``all`` to its groups, as in TTP; data passed to ``Parse`` under a tag's name keeps the tag's ``groups=``. Routing applies within each ``<template>``: an ``<input>`` tag in a child ``<template>`` belongs to that template, so its data and ``groups=`` reach only that template's groups, and only that template's groups' ``input=`` can claim it. Names are split on the template's ``pathchar`` (``pathchar="/"`` and ``name="a/b"`` is ``a.b``).

**Example:**

.. code-block:: xml

   <input name="config" groups="interfaces, vlans" load="text">
   ...
   </input>

load
----

``load="text"``, ``load="python"`` (the default), ``load="yaml"``, ``load="json"``

``load="text"`` makes the tag's text the input data. Any other loader reads
the tag's text as input parameters (``url``, ``extensions``, ``filters``,
``groups``, ``functions``, ``extract_commands``, ...), as if they were
attributes, as Python TTP does; one given both ways takes the body's value. A
``python`` body is ``name = value`` lines whose values are Python literals.
A body that loads as a value that isn't a dict (a ``yaml`` or ``json``
string, a list, a number) fails the compile, as Python TTP fails on it with an
``AttributeError``. A body the loader can't read (Python that doesn't compile,
invalid YAML or JSON), or that loads as an empty value, is ignored, as in
TTP, and ``GetWarnings()`` says so. Give ``load="text"`` to make the body
data. ``load`` is read without the spaces around it, as in TTP.

**Example:**

.. code-block:: xml

   <input name="config" load="text">
   interface Loopback0
   </input>

url, extensions, filters
------------------------

``url="path"``, ``extensions="txt, log"``, ``filters="regex"``

``url`` names a file, or a directory whose files (not its subdirectories) are
each an input datum, read in name order. A relative path is relative to the
working directory, after the template's ``base_path``, which is put in front of
it as text. In the tag's body ``url`` can be a list of paths. A ``url`` that
names no file or directory fails the parse (Python TTP parses the path as
text). A ``load="text"`` tag reads its ``url`` when it has no body, as in
Python TTP; with a body, the body is the data. Data passed to ``Parse`` (the
map of inputs) under the tag's name replaces the files: they are not read.

``extensions`` keeps a directory's files whose last ``.``-separated name part
is one of them; ``extensions="txt, log"`` is two extensions (in Python TTP the
attribute is one extension, so give a list in the body to write a template
both read the same way). ``filters`` is a regex: a file is kept when it is
found in the file's name (Python's ``re.search``); in the body it can be a
list, and a file must match every one.

**Example:**

.. code-block:: xml

   <input name="logs" url="./device_logs/" filters="^r\d+_" extensions="log"/>

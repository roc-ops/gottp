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

``load="text"``

``load="text"`` makes the tag's text the input data. gottp doesn't yet read a
``python``, ``yaml`` or ``json`` body as input parameters, as TTP does
(`#246 <https://github.com/roc-ops/gottp/issues/246>`_).

**Example:**

.. code-block:: xml

   <input name="config" load="text">
   interface Loopback0
   </input>

url, extensions, filters
------------------------

``url="path"``, ``extensions="txt, log"``, ``filters="regex"``

In Python TTP these name the files or directories to load, filtered by
extension or by a regex on the file name. gottp reads these attributes but
doesn't load any files in this release
(`#246 <https://github.com/roc-ops/gottp/issues/246>`_,
`#94 <https://github.com/roc-ops/gottp/issues/94>`_). Pass the files' text to
``Parse`` instead.

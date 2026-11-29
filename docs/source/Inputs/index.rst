Inputs
======

Input system is used to define various input data sources, help to retrieve data, prepare it and map to the groups for parsing.

Input tags (``<input>``, or the short names ``<i>`` and ``<in>``) can be defined within templates or data can be provided programmatically via the API.

Inline text
-----------

An ``<input>`` tag's text is input data when ``load="text"`` (TTP's default
is ``python``, so give ``load="text"`` explicitly):

.. code-block:: xml

   <input name="config" load="text">
   interface Loopback0
    ip address 192.168.0.1/24
   </input>

Data passed to ``Parse`` under the same name replaces the tag's text.

Loading files
-------------

As in Python TTP, an ``<input>``'s ``url`` names a file, or a directory whose
files are each an input datum of their own, and ``extensions`` and
``filters`` pick a directory's files:

.. code-block:: xml

   <input name="configs" url="./configs/" extensions="txt"/>

   <group name="interfaces">
   interface {{ interface }}
   </group>

A relative path is relative to the working directory, after the template's
``base_path`` (see :doc:`../Template Tag/Template Tag`), which is put in front
of the path as text. A directory's files are read in name order (TTP takes the
file system's order), and its subdirectories are skipped. With
``results="per_input"`` (the default) each file gives its own result, and the
``getfilename`` variable getter gives the file's path. gottp reads files as
UTF-8, with ``\r\n`` line ends read as ``\n``, as Python does. A ``url`` that
names no file or directory fails the parse; Python TTP parses the path itself
as text data. Data passed to ``Parse`` (the map of inputs) under the tag's
name replaces the files, which are then not read, as it replaces a
``load="text"`` tag's text.

The parameters can be written in the tag's body instead, read with the
``load`` attribute's loader: ``python`` (the default, ``name = value`` lines),
``yaml`` or ``json``. A body parameter overrides an attribute of the same
name, and ``url``, ``extensions`` and ``filters`` can be lists there:

.. code-block:: xml

   <input name="configs" load="yaml">
   url:
     - "./site_a/"
     - "./site_b/r1.txt"
   extensions: ["txt", "log"]
   groups: "interfaces"
   </input>

A top-level group's ``input=`` that names no ``<input>`` tag is read as a path
too, after ``base_path``: a file, or each file in a directory (with no
extension or filter). A name that is neither, such as an input name passed to
``Parse``, or a glob, loads nothing.

.. code-block:: xml

   <group name="interfaces" input="./configs/r1.txt">
   interface {{ interface }}
   </group>

.. warning::

   Template text from an untrusted source is not safe to compile or parse,
   as in Python TTP: its ``<input url=...>``, group ``input=``,
   ``<extend template=...>``, ``<vars include=...>`` and
   ``<lookup include=...>`` read any file the process can, and the file's
   text can show in the results, errors and warnings. For such text, compile
   with the Go library's ``CompileOptions{Sandbox: true}`` (the Python-style
   API: ``NewParserWithOptions(&ParserOptions{Sandbox: true})``): a ``url``,
   ``<extend>`` or ``include=`` then fails the compile, and a group's
   ``input=`` names only an input you pass, never a file. See
   :doc:`../Outputs/Returners` for the other side effects it turns off. In
   the browser editor, which has no file system, a ``url`` fails the parse
   and a group's ``input=`` loads nothing.

Input Attributes
----------------

.. list-table:: Input attributes
   :widths: 15 85
   :header-rows: 1

   * - Attribute
     - Description
   * - ``name``
     - Identifies the input (default: ``Default_Input``)
   * - ``groups``
     - Comma-separated list of group(s) that should be used to parse input data
   * - ``load``
     - ``text`` makes the tag's text the input data; ``python`` (the default), ``yaml`` or ``json`` reads the tag's text as input parameters
   * - ``url``, ``extensions``, ``filters``
     - The files or directories to read, and which files of a directory to keep
   * - ``functions``, ``macro``, ``extract_commands``
     - Input functions; see :doc:`Functions`

Programmatic Input
------------------

Inputs are usually passed to ``Parse``. ``Inputs`` maps a name to its text,
so each name holds one input. To add several inputs under one name, use the
Python-compatible API: ``AddInput`` with a name that was already added keeps
both inputs, as TTP does.

.. code-block:: go

   compiled, _ := gottp.CompileTemplate(template)
   result, _ := compiled.Parse(
       gottp.Inputs{
           "Default_Input": "interface Loopback0\n ip address 192.168.0.1/24",
           "config2": "interface Vlan100\n ip address 10.0.0.1/24",
       },
       nil,
       nil,
   )

Input Mapping to Groups
-----------------------

Groups can specify which inputs to parse using the ``input`` attribute:

.. code-block:: xml

   <input name="config1" load="text">...</input>
   <input name="config2" load="text">...</input>

   <group name="interfaces" input="config1">
   interface {{ interface }}
   </group>

   <group name="vlans" input="config2">
   vlan {{ vlan }}
   </group>

A group without an ``input`` attribute parses every input that no group names in its ``input``.

.. toctree::
   :maxdepth: 2

   Attributes
   Functions


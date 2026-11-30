YANG Validation
===============

GoTTP can check a group's records against a YANG schema. This is a gottp
feature. Python TTP's nearest equivalent is the output function
``validate_yangson``, which gottp doesn't port: a template that uses it
compiles with a warning and fails the parse
(`#276 <https://github.com/roc-ops/gottp/issues/276>`_).

Turning it on
-------------

1. Give the group a ``yang`` attribute: the module name or prefix, a colon,
   and the path to the node each record maps to.
2. Pass the modules in ``ParseOptions.YANGModules``.
3. Call ``ParseWithValidation``. ``Parse`` ignores ``YANGModules`` and never
   validates.

.. code-block:: go

   const module = `module ifs {
     namespace "urn:ifs";
     prefix ifs;
     container interfaces {
       list interface {
         key name;
         leaf name { type string; }
         leaf mtu { type uint16 { range "68..9216"; } }
       }
     }
   }`

   const template = `<group name="interfaces" yang="ifs:interfaces/interface">
   interface {{ name }}
    mtu {{ mtu | to_int }}
   </group>`

   ct, err := gottp.CompileTemplate(template)
   if err != nil {
       panic(err)
   }
   res, err := ct.ParseWithValidation(
       gottp.Inputs{"Default_Input": "interface Gi1\n mtu 99999\n"},
       nil,
       &gottp.ParseOptions{
           YANGModules: &gottp.YANGModules{Modules: map[string]string{"ifs": module}},
       },
   )
   if err != nil {
       panic(err) // also returned when a module fails to load
   }
   v := res.ValidationResults["interfaces"]
   fmt.Println(v.Valid) // false
   for _, e := range v.Errors {
       fmt.Println(e)
   }
   // YANG validation error in group 'interfaces' at path 'ifs:interfaces/interface',
   // field 'mtu': Field 'mtu' value is out of range in item 0

``ValidationResults`` maps each group with a ``yang`` attribute to a result
with ``Valid``, ``Errors`` and ``Warnings``. Every such group gets an entry,
even with no records. With several inputs, a group's results are merged: it is
valid only if it is valid for every input. The parsed data is in
``res.Data`` either way; validation doesn't change it.

The path
--------

* The path names data nodes. ``choice`` and ``case`` statements are left out of
  it.
* It must name the node each record maps to: the ``list``, not its container.
  A path one level too high is an error that suggests the right one:
  ``YANG path 'ifs:interfaces' defines none of the fields mtu, name; ... did
  you mean ifs:interfaces/interface?``
* A prefix that several loaded modules claim is an error.
* The variables of a dynamic path (``name="interfaces.{{ name }}"``) are
  validated too.

Modules
-------

``YANGModules`` has three sources, which can be combined:

.. code-block:: go

   type YANGModules struct {
       Modules map[string]string // name -> module or submodule text
       Files   []string
       URLs    []string
   }

Submodules are accepted. Load the parent module together with every submodule
it includes. A submodule can use its module's and its siblings' typedefs and
groupings without including them, as in YANG 1.1. Identities, features and
extensions from a sibling it doesn't include are not linked, so such a
submodule fails to load.

What is checked
---------------

Values are checked as JSON values. A match variable is a string unless a
function converts it, so an integer leaf needs ``to_int``:
``mtu {{ mtu }}`` gives ``Field 'mtu' has invalid type string in item 0,
expected uint16``.

Errors (``Valid`` is false):

* types, including integer leaves that get a fractional number, and integers
  beyond 64 bits (compared exactly);
* ``range`` and ``length`` (``length`` counts characters), including the
  restrictions of a union's member types: a value must be valid for one of
  them, restrictions included (RFC 7950 9.12);
* ``pattern`` (patterns gottp can't check give a warning);
* enumeration and identityref membership;
* list keys, with ``ParseOptions.YANGStrictListKeys`` (see below);
* mandatory leaves, ``anydata`` and ``anyxml``, including those inside a
  non-presence container the record doesn't hold. Such a container exists
  whenever its parent does (RFC 7950 7.5.1), so a record without ``state``
  gets ``Required field 'oper' is missing`` at ``.../state``. A presence
  container, a list or a case that is absent is not required;
* ``min-elements`` and ``max-elements`` of lists and leaf-lists inside a
  record (``Field 'vlans' has 5 entries, more than max-elements 4``). An
  absent list with ``min-elements`` is an error where a mandatory leaf there
  would be. A single record where a list is expected (a child group with one
  record) counts as one entry;
* ``choice``/``case``: a mandatory choice needs a node from one case, nodes
  from two cases are an error, and the case that is present is checked like
  its parent.

A ``uses`` statement's ``refine`` (RFC 7950 7.13.2) applies: a refine's
``presence``, ``mandatory``, ``if-feature``, ``min-elements`` and
``max-elements`` change what is required of its target node, which can be a
node under the grouping's top (``refine outer/inner { presence "x"; }``). A
refine gottp can't apply (a value it can't read, a path it can't follow to
the end, or a target a ``deviation`` also changes) leaves its target and the
nodes under it out of these checks: nothing there is required, and entry
counts aren't checked.

gottp doesn't evaluate ``when`` or ``if-feature``. A node under either, on the
node itself, on the ``uses`` or ``augment`` that adds it, or from a
``refine``, is never required:
its mandatory nodes and ``min-elements`` don't apply, as if the condition were
false or the feature unsupported. Data that is present is still checked. So
gottp passes some data that yangson rejects
(`#345 <https://github.com/roc-ops/gottp/issues/345>`_).

Records are validated as a full data tree, state data included, as yangson
does with content type ``all`` (``validate_yangson``'s default in TTP). So a
mandatory leaf under ``config false`` is required too, even when the template
parses configuration only.

Warnings (``Valid`` is unchanged):

* a field the schema doesn't define (``Field 'extra' not defined in YANG
  schema``);
* a missing list key, unless ``YANGStrictListKeys`` is set (see below).

List keys
~~~~~~~~~

Every entry of a list with a ``key``, a record of the list the path names or
an entry of a list inside a record, needs each key leaf (RFC 7950 7.8.2). A
key in a dynamic path (``name="interfaces.{{ name }}"``) counts. A
``config false`` list without ``key`` needs none.

By default a missing key is a warning, not an error: a parsed record is often
completed by a later processing step, which assigns its key (a sequence
number, say). There is one warning per list and key, whatever the number of
entries without it, counting the entries of every input:

.. code-block:: text

   List key 'sequence-number' is missing in 12922 of 12922 items (first: item 0); YANG requires it in instance data

The count is per result: for a nested group, whose results are keyed by
the parent record (``interfaces[0]``, ``interfaces[1]``), each
``name[N]`` gets its own warning and count. A single record gives ``List key
'name' is missing in item 0; YANG requires it in instance data``, or, without an item, ``List key 'name' is missing; YANG
requires it in instance data``.

To make it an error, as yangson does, set ``YANGStrictListKeys``. Each entry
without the key is then an error, so the group is not ``Valid``:

.. code-block:: go

   res, err := tmpl.ParseWithValidation(inputs, nil, &gottp.ParseOptions{
       YANGModules:        modules,
       YANGStrictListKeys: true,
   })
   // res.ValidationResults["interfaces*"].Errors:
   //   List key 'name' is missing in item 0
   //   List key 'name' is missing in item 1

Not checked:

* the uniqueness of list keys, and ``unique``
  (`#344 <https://github.com/roc-ops/gottp/issues/344>`_);
* ``min-elements`` and ``max-elements`` of the list the path names, whose
  entries are the group's records
  (`#343 <https://github.com/roc-ops/gottp/issues/343>`_);
* ``when`` and ``if-feature`` (`#345 <https://github.com/roc-ops/gottp/issues/345>`_),
  ``must`` and ``default``.

Errors and warnings come in the same order on every run. For each record,
the order is: missing keys (with ``YANGStrictListKeys``), missing nodes and entry counts, then type errors
by field name, then ``range``, ``length`` and ``pattern`` errors by field
name.

Which records are checked
-------------------------

Each record the group saves is checked as it was parsed, before saving
changes it:

* A record that a ``**`` path merges into an earlier one is checked with its
  own values. In the results the earlier record's values win, as in TTP, so
  ``CPU 3 load 5`` then ``CPU 3 load 900`` gives ``load`` 5 in ``res.Data``
  and an out-of-range error on item 1. What the record's child groups save
  into the merged dict, and the keys the record doesn't have, come from that
  dict, so the children's data is checked with the record.
* With ``itemize``, the records the values come from are checked, not the
  itemized values. When the group has child groups, their records have no
  dict to go into (the path holds the itemized values), so only the fields
  the record holds are checked: their types and restrictions, not the keys
  and other nodes it lacks.

Where an error came from
------------------------

Errors carry the group, path, field and message. With
``ParseOptions.EnableSourceMap``, ``Input``, ``Line`` and ``Column`` say where
in the input the field came from: the input's key in the source map, and a
1-based line and column (the column of the variable's text, counted as the
source map counts it). An error about a field that no match captured (a
missing field, or a node inside a container) has its record's first line.
Without source maps, ``Input`` is empty and ``Line`` and ``Column`` are 0.

Streaming
---------

``ParseStream`` doesn't validate. With ``YANGModules`` set and a group with a
``yang`` attribute, it returns ``*TemplateNotStreamableError`` before calling
the callback.

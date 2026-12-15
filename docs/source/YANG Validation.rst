YANG Validation
===============

GoTTP can check a group's records against a YANG schema. This is a gottp
feature, with its own rules, described here.

Python TTP validates the results against YANG modules with the output
function ``validate_yangson``, which gottp ports too
(`#276 <https://github.com/roc-ops/gottp/issues/276>`_; see
:doc:`Outputs/Functions`). The two share gottp's YANG engine but differ:

* ``validate_yangson`` validates the whole result of each input as an RFC
  7951 instance, from the root, and gives yangson's verdicts and errors
  (where gottp can decide them) in the output's result, in TTP's shape. It loads the modules from a directory
  and a YANG library, as yangson does, and fails the parse where gottp can't
  decide what yangson does (an XPath expression that makes yangson raise a
  Python exception, for one), rather than give another verdict.
* The group ``yang`` attribute validates each group's records against the
  node its path names, with ``ParseWithValidation``, and reports gottp's own
  errors and warnings beside the results, which it doesn't change. It is
  lenient where parsed records may be incomplete (a missing key is a
  warning, a ``when`` or ``must`` it can't decide is a warning).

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
       Modules  map[string]string // name -> module or submodule text
       Files    []string
       URLs     []string
       Features []string // supported features; nil: if-feature not evaluated
   }

Submodules are accepted. Load the parent module together with every submodule
it includes. A submodule can use its module's and its siblings' typedefs and
groupings without including them, as in YANG 1.1. Identities, features and
extensions from a sibling it doesn't include are not linked, so such a
submodule fails to load.

``Features`` names the features the modules support (RFC 7950 7.20.1), as
``"module:feature"`` or a feature name alone for that feature of every module
that defines it. A name no loaded module defines is ignored, with a warning in
each ``yang=`` group's results (``YANGModules.Features names x, which no loaded
YANG module defines; ignored``), so one list can serve several module sets.
See `when and if-feature`_ for what it changes.

.. important::

   ``Features: nil`` and ``Features: []string{}`` do different things. ``nil``
   (the default) does not evaluate ``if-feature`` at all. Any non-nil list,
   even an empty one, evaluates every ``if-feature``: a feature the list
   doesn't name is unsupported, so data under it is an error. An empty list
   says the device supports no feature.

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
  its parent;
* a ``must`` that evaluates to false (``Field 'hi' fails must ". >= ../lo":
  hi is below lo in item 0``, with the statement's ``error-message`` when it
  has one), on each data node it is on: each list entry and leaf-list
  element, a leaf's value, a container, and the record itself (see `must`_);
* data under a ``when`` that evaluates to false, or under an ``if-feature``
  whose feature ``YANGModules.Features`` doesn't list (see `when and
  if-feature`_);
* a repeated key or ``unique`` value in a list inside a record, with
  ``YANGStrictListKeys`` (see `List keys and unique`_);
* more entries than the ``max-elements`` of the list the path names, or fewer
  (but some) than its ``min-elements``, in one of its instances in the results
  (see `Entry counts of the path's list`_).

A ``uses`` statement's ``refine`` (RFC 7950 7.13.2) applies: a refine's
``presence``, ``mandatory``, ``if-feature``, ``min-elements`` and
``max-elements`` change what is required of its target node, which can be a
node under the grouping's top (``refine outer/inner { presence "x"; }``). A
refine gottp can't apply (a value it can't read, a path it can't follow to
the end, or a target a ``deviation`` also changes) leaves its target and the
nodes under it out of these checks: nothing there is required, and entry
counts aren't checked.

Records are validated as a full data tree, state data included, as yangson
does with content type ``all`` (``validate_yangson``'s default in TTP). So a
mandatory leaf under ``config false`` is required too, even when the template
parses configuration only.

Warnings (``Valid`` is unchanged):

* a field the schema doesn't define (``Field 'extra' not defined in YANG
  schema``);
* a missing list key, unless ``YANGStrictListKeys`` is set (see below);
* a repeated key or ``unique`` value in a list inside a record, unless
  ``YANGStrictListKeys`` is set, and among a group's records (see `List keys
  and unique`_);
* more records than the ``max-elements`` of the list the path names, or fewer
  (but some) than its ``min-elements``, where the entries in the results can't
  be counted, and for a child group's records (see `Entry counts of the path's
  list`_);
* a ``when`` or ``must`` that is unknown (see `when and if-feature`_ and
  `must`_), which leaves something unchecked: whether a node present under
  the ``when`` may exist, whether a node absent under it is required (only
  for a node that would be), or the ``must``. Before #652 these were
  accepted silently.

when and if-feature
~~~~~~~~~~~~~~~~~~~

A node under a ``when`` or an ``if-feature`` (RFC 7950 7.21.5, 7.20.2), on
the node itself or on the ``uses``, ``augment``, ``choice`` or ``case`` that
adds it, or added by a ``refine``, exists only while its conditions hold.
gottp evaluates each condition for each data node to true, false or unknown:

* **true**: the node's mandatory leaves, mandatory choices and
  ``min-elements`` apply, as for any other node;
* **false**: data for the node is an error (``Field 'ethernet' is present, but
  its condition (when "derived-from-or-self(../type, 'ianaift:ethernetCsmacd')")
  is false in item 0``), and nothing is required of it;
* **unknown**: nothing is required of the node, and data for it is checked as
  if it existed. This was gottp's behaviour for every condition before v0.3.
  An unknown ``when`` is reported (#652): data for the node gets a warning
  that whether it may exist isn't checked (``Field 'ethernet' is present
  under when "...", which gottp can't decide here (...), so whether the field
  may exist isn't checked``), and so does a node absent under it that would
  be required if the ``when`` held (``Field 'ethernet' is required if when
  "..." holds, ...``). An unknown ``if-feature`` (``YANGModules.Features``
  not set) is not reported: leaving it unevaluated is the caller's choice.

A ``when`` is parsed by a port of yangson's XPath parser, so it takes what
yangson takes: location paths with predicates (``../a[name = 'x']``), the
axes (``ancestor::``, ``following-sibling::``, ...), ``*`` and ``node()``,
``|``, ``+``, ``-``, ``*``, ``div`` and ``mod``, and every function yangson
has (``re-match()``, ``deref()``, ``enum-value()``, ``bit-is-set()``,
``concat()``, ``substring()``, ``translate()``, ``sum()``, ``round()``, ...).
A name's prefix names its module. Where gottp decides a condition, it decides
it as yangson would and as XPath 1.0 (RFC 7950) would; where the two would
decide it differently, or gottp can't tell, it is unknown.

A condition is unknown when:

* its path leaves the record (``..`` above the node the ``yang`` path names,
  an absolute path, the ancestor axis), or names a node the schema doesn't
  have there;
* it reaches a node the record doesn't hold. Another group, input or
  processing step may provide it, a leaf may have a ``default`` (yangson
  evaluates with it), and a non-presence container exists whenever its parent
  does, so ``../type = 'x'`` decides nothing for a record without ``type``,
  and nor does ``not(../shutdown)``. A wildcard (``../*``) or descendant step
  is unknown for the same reason;
* it compares a value whose JSON form is not its XPath string, or whose
  string yangson and RFC 7950 read differently: identityref (use
  ``derived-from()``), leafref, instance-identifier, and unions with a
  non-string member type (decimal64, bits and binary are read in their
  canonical form);
* the record holds only some of its data (an itemized record of a group with
  children, see `Which records are checked`_);
* XPath 1.0 and yangson, which compares Python values, would decide it
  differently: a node-set compared with a boolean (``../enabled = true()``);
  ``=`` or ``!=`` between a number and a node that is not an integer or
  decimal64 leaf (``../name = 1`` with ``name`` ``"1"``; a string that is no
  number at all still compares unequal); ``=`` or ``!=`` between a string,
  number or boolean of different types (``'1' = 1``); a string Python's
  ``float()`` reads otherwise than XPath's ``number()`` (``'Infinity'``,
  ``'1e3'``); ``<`` and the like between two strings; a number, ``position()``
  or ``last()`` in a predicate (yangson picks from the whole node-set);
  ``mod`` and ``substring()`` where Python's results differ (``-5 mod 3``);
  ``translate()`` with a repeated character; ``normalize-space()`` of
  whitespace that isn't XML's; the boolean of NaN; the first node of a
  node-set whose order differs; the value of ``or`` and ``and`` used other
  than as a truth value, as yangson's is the deciding operand's
  (``(../a or ../b) = true()``, ``string(../a or ../b)``), unless that
  operand is a boolean; and the string value of the dummy node a ``when`` on
  a node is evaluated at (``. = ''``), which RFC 7950 gives none;
* yangson raises on it (``ceiling()`` of infinity, ``floor()`` of NaN, a
  ``re-match()`` pattern it rejects, ``<`` between a boolean and a string).
  yangson evaluates every ``when`` of an object, even of a node the data
  doesn't have, so it then rejects every instance;
* a path reaches more than 256 nodes, as a ``when`` that counts a long list's
  sibling entries does: evaluating it for every entry would make validation
  quadratic.

A ``when`` on a data node is evaluated at a dummy node standing for the node
(RFC 7950 7.21.5), whichever path reaches it: ``../../c/c1`` in a ``when`` of
``c/c1`` reaches the dummy, not the record's value.

An ``if-feature`` is unknown unless ``YANGModules.Features`` is set. With it
set (even to an empty list, which supports no feature), a feature it lists is
supported and any other is not, as in yangson's YANG library. It is evaluated
on data nodes, and on enums, bits and identities: a value whose enum, bit or
identity (or an identity it derives from the base through) is under an
unsupported feature is an error. A feature the list names whose own
``if-feature`` (the features it depends on, RFC 7950 7.20.1) is false is not
supported, with a warning (``YANGModules.Features names m:f, whose
if-feature ... is false; not supported``); yangson rejects such a YANG
library. Unknown is the
default because gottp can't tell which features a device supports: assuming
every feature would require nodes the device may not have, and assuming none
would reject data it does have.

Conditions under an absent non-presence container are not evaluated: nothing
under one is required there.

must
~~~~

A ``must`` (RFC 7950 7.5.3) on a data node, its own or one a ``refine``
adds, is evaluated with the node as the context node, on each data node of
the record it is on: each list entry and leaf-list element, a leaf's value,
a container, and the record itself when the node the ``yang`` path names has
one. It is evaluated by the same XPath evaluator as a ``when``, so it is
true, false or unknown in the same cases. False is an error, with the
statement's ``error-message`` when it has one; unknown is a warning that the
``must`` isn't checked (``Field 'hi' has must ". >= ../lo", which gottp
can't decide here (...), so it isn't checked``), typically for a ``must``
that reads a node the record doesn't hold. An optional leaf the record
doesn't hold, or a non-presence container holding only such leaves, is
absent, an empty node-set, so ``not(ds/node) or ds/node = us/node`` is
decided when neither leaf is there (#931). A missing leaf isn't taken as
absent, so a ``must`` that needs it stays unknown (one the held data decides
on its own is still decided), when the record holds only part of its data,
when another group of the template saves at the record's node or below it (a
``_`` segment is skipped, so a parent saves into its ``_`` child's node, and
an unnamed child into its parent's), when the record holds a path value
(``a`` in ``top.{{ a }}``, which the output holds as a key rather than a
leaf; a variable filling the bound list's own key segment and named as the
key, ``k`` in ``top.ent.{{ k }}``, is the key leaf and doesn't count; a
path value is never read as the record holds it, since the output doesn't
hold it as a leaf: where the path the record was saved at, its keys as the
output has them, names the node exactly from the module's top node down
(a ``*`` in a key value is its text, a ``*`` on a container's segment or
on a list's name or key segment makes a list where the output has the
container or the list's keyed map, and segments above the top node are a
prefix, #785), the
path value is absent there and the ``must`` is decided, and otherwise a
``must`` that reads it stays unknown, #956), when the group itemizes its
records (with an
``itemize`` attribute or function, any ``chain``, or a ``functions`` that
names a variable whose value is known only when it runs: one the parse
passes or the template is compiled with, a getter, or, when the group's
functions are read from the datum's variables (with the parse's own group
functions, or when the parse passes a variable the group's functions or
defaults read), any name a ``record``, ``count`` or ``gpvlookup(...,
record=...)`` of the template may save, whatever its shape (``gpvlookup``
saves under its ``record`` as the run keys it, so ``record=True`` saves
``true`` and ``record=None`` saves ``null``), or any name at all when the
template calls a match function the parse or the compile registers of its
own with keyword arguments, or under a name that always gets them
(``record``, ``set``, ``lookup``, ``gpvlookup`` and the like), which may
then save one; a template variable whose own value can't itemize, or a name
no variable can have, such as a function's own, is read as it is), when
another group's ``itemize`` path saves at the node, above it or below it,
when a ``<vars name>`` path saves at the node or below it, or above it with
a variable named as the node's key there or at a dynamic path, when any
group of the template has a ``chain`` or a ``functions`` that names such a
variable, when several inputs merge into one ``per_template`` result, or
when an ``<output>`` has a macro or functions, which may change the results
after they are validated, and for a mandatory leaf, a key, a leaf with a
default, a leaf-list, a list, a presence container and a node above the
record. This is yangson's check (``validate_yangson`` checks the same
statements on the same nodes), except that gottp reports every false
``must``, where yangson stops at the first, and warns where it can't decide
over a record, where yangson, which sees a whole instance and supplies
defaults, decides. A ``must`` a ``deviation`` adds, replaces or deletes is
not applied; a warning says the node's ``must`` statements aren't checked.

List keys and unique
~~~~~~~~~~~~~~~~~~~~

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

The entries of one list instance must have distinct keys (RFC 7950 7.8.2) and
distinct values of each ``unique`` statement's leaves (7.8.3). gottp compares
values as JSON gives them (``1`` and ``1.0`` are the same; ``"1"`` and ``1``
too, except for a union or leafref leaf, where they may be values of different
member types and count as different), and leaves out of a ``unique`` check an entry that lacks one of its
leaves. A list a ``deviation`` changes has only its key checked.

* **A list inside a record** (as a child group saves it) is one list instance.
  A repeat is a warning by default, one per list and key or ``unique``, with a
  count: ``List 'unit' has 1 entry that repeats the key (id) of an earlier
  entry of the same list (first: entry 2 repeats entry 0, id="0" in item 0);
  YANG requires them to differ``. With ``YANGStrictListKeys`` each repeating
  entry is an error: ``List 'unit' entry 2 repeats the key (id) of entry 0:
  id="0" in item 0``. The default is a warning for the same reason as a missing
  key, and so that upgrading doesn't make a group that was ``Valid`` invalid.
* **The records of a group** whose path names the list are its entries, but
  not provably of one instance: a ``**`` path merges records that share a key
  into one entry, another group or input may add entries to the same
  instance, and ``per_input`` results keep each input apart. A repeat among
  one input's records is therefore always a warning, also with
  ``YANGStrictListKeys``:
  ``1 of 3 records repeat the key (name) of an earlier record (first: item 1
  repeats item 0, name="a"); if the records are entries of one list instance,
  YANG requires them to differ``. Records of different inputs are not
  compared. Nor are the records of a group with a dynamic path
  (``name="interfaces.{{ name }}"``), or of one whose path names a list under
  another list (``.../interface/subinterfaces/subinterface``): those are
  normally entries of several instances, one per parent entry.

Entry counts of the path's list
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~

The records of a top group are entries of the list its path names, and the
records saved at one place in the results are the entries of one instance of
that list. So the ``min-elements`` and ``max-elements`` of the list are checked
per place, against the final results: when the parse has saved every record,
before outputs run, gottp counts the entries at each place where the group
saved records. A count beyond the limits is an error where it is certain:

.. code-block:: text

   List 'interface' has 3 entries in the results at 'interfaces.interface' of input 'in', more than its max-elements 2

``yang`` says that each record is an entry of the list, not that the results'
paths mirror the YANG tree: one list can be split across several places (two
groups ``ifs.phys`` and ``ifs.log`` naming the same list, or
``name="{{ kind }}.ifs"``). A place can't hold more of the list's entries than
the list has, but it can hold fewer. So:

* more than ``max-elements`` is an error when every record at the place was
  saved by a group whose ``yang`` names the list (records of a group without
  ``yang``, or naming another node, may not be its entries);
* fewer than ``min-elements`` is an error only when, besides, the place holds
  the whole list: every group of the template whose ``yang`` names the list is
  a top group saving to this one path, with no dynamic, null (``_``) or
  anonymous segment, and the records there matched input (not only the
  ``default=`` record of a group whose start lines matched nothing).

Otherwise the breach is a warning that says why: ``List 'intf' has 1 entry in
the results at 'lo.ifs' of input 'in', fewer than its min-elements 2; not an
error, as the place may not hold the whole list: group '{{ kind }}.ifs' has a
dynamic or null segment in its path, so the list's entries can be split across
several places``.

The count is of the results, after merges, filters and macros, as yangson would
count the list's entries there:

* A record that a filter (``contains``, ``exclude``, a macro returning
  ``False``, ...) drops isn't counted.
* Records a ``**`` path merges into one dict are one entry.
* Records another group saves at the same place count too, with or without a
  ``yang`` attribute of its own (with a warning, not an error, unless its
  ``yang`` names the same list, see above).
* With ``per_input`` results (the default), each input's results are their own
  instance, and the message names the input. With ``per_template``, the
  records of every input saved at one place are one instance.
* A path with a dynamic segment before its last one
  (``name="{{ host }}.interfaces"``) has a place per value, counted against
  ``max-elements`` (``min-elements`` is a warning there).
* A record whose fields ``del`` or a macro removed is still an entry: a
  record collapsed to ``{}`` counts.
* Records an ``output`` (of the group or of the template) drops are counted:
  the count is of the results before outputs run.
* A group with an ``output`` of its own is counted in its results before the
  output runs.
* A place without records is not checked: the list's parent may not exist
  there, and ``min-elements`` applies only when it does (RFC 7950 7.7.5).

Where the entries at a place can't be counted for certain, the count is a
warning, never an error, and says why; the group's own records there are
compared: ``The group saved 4 records for list 'intf' at 'ifs' of input 'in',
more than its max-elements 3; not an error, as its entries there can't be
counted: the results there hold values that are not records (an itemized
value, or a macro's result that isn't a dict)``. That is so when:

* the place holds values that aren't records: another group's itemized
  values, or a group macro's result that isn't a dict;
* the path has a null segment (``_``), which merges a record into another
  element;
* the group has no name, so its records are saved under ``_anonymous_`` with
  every other anonymous group's;
* the place is no longer in the results.

Not counted at all, as before: a group whose path ends in a dynamic segment
(``name="interfaces.{{ name }}"``), whose records each have a place of their
own, so the list instance is the dict around them; a group whose path names a
list under another list, whose instances (one per entry of that list) a
group's results don't tell apart. A child group's records are entries of a
list inside its parent's record, which the parent's ``yang`` check counts as
an error; the child group's own count is a warning, per parent record, as
before, and so is the count of an itemized group without a path, whose
records aren't saved (its results are the itemized values): ``The group has 3
records for list 'interface', more than its max-elements 2; if they are
entries of one list instance, YANG allows at most 2``.

The count errors and warnings have no input position, and come after all the
group's other errors and warnings. ``ParseStream`` doesn't validate (see
`Streaming`_). There is no option to make the warnings errors: where gottp can't
count the entries, it can't tell that the limits are broken.

Not checked: ``default``, and the uniqueness of keys across groups and
inputs.

Errors and warnings come in the same order on every run. For each record,
the order is: missing keys (with ``YANGStrictListKeys``), missing nodes and entry counts, then by field
name a false condition, type errors and the repeats in the field's list,
then ``range``, ``length`` and ``pattern`` errors by field name. The warnings
about a group's records (repeats, counts) come after its records'.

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
* With ``itemize``, the records the values come from are checked, and the
  itemized values at the group's node too: a value that isn't a record where
  YANG has a container or a list entry is an error (``'top.sys[0]' in the
  output of input 'Default_Input' is "x", not a record, where YANG has an
  instance of the container 'sys' there``, #958). Values itemized into a
  leaf-list are checked as its elements on the records. When the group has
  child groups, their records have no dict to go into (the path holds the
  itemized values), so only the fields the record holds are checked: their
  types and restrictions, not the keys and other nodes it lacks.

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

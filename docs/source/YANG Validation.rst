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
* ``range`` and ``length`` (``length`` counts characters);
* ``pattern`` (patterns gottp can't check give a warning);
* enumeration and identityref membership;
* mandatory leaves;
* ``choice``/``case``: only one case, and the mandatory nodes of the case that
  is present.

Warnings: a field the schema doesn't define (``Field 'extra' not defined in
YANG schema``).

Not checked: list keys and their uniqueness, ``unique``, ``min-elements`` and
``max-elements`` (`#171 <https://github.com/roc-ops/gottp/issues/171>`_),
``when``, ``must``, ``default``, a mandatory leaf inside an absent container
(`#170 <https://github.com/roc-ops/gottp/issues/170>`_), range and length
restrictions on union members
(`#123 <https://github.com/roc-ops/gottp/issues/123>`_), and records merged by
``**`` paths and ``itemize`` (`#183 <https://github.com/roc-ops/gottp/issues/183>`_).

Errors carry the group, path, field and message. ``Line`` and ``Column`` are
always 0 (`#51 <https://github.com/roc-ops/gottp/issues/51>`_).

Streaming
---------

``ParseStream`` doesn't validate. With ``YANGModules`` set and a group with a
``yang`` attribute, it returns ``*TemplateNotStreamableError`` before calling
the callback.

# Schema bundle: one module per platform and software version

Status: superseded by [ADR 0004](0004-schema-identity-per-command-without-version.md).

A schema bundle has one YANG module per platform and software version (`cisco-ios-15-2`), with one submodule per command, rather than one module per platform with a container per software version and groupings shared across versions. Both validated in gottp. We chose the per-version module because it mirrors the parser library folder (a full copy per software version), it keeps the existing modules and their revisions unchanged when a software version is added, and it needs no code to find shared groupings or wire `uses`. The cost is duplicated schema text across software versions, which the library already accepts. Changing this later would move every bundle path a consumer depends on.

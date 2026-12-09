# GoTTP Documentation

This directory holds GoTTP's documentation:

- [USER_GUIDE.md](USER_GUIDE.md): the user guide (Markdown)
- [PARSER_LIBRARY.md](PARSER_LIBRARY.md): parser libraries, gates 1 and 2, the `gottp` command, MCP, the sample guard and the editor
- [MIGRATION_GUIDE.md](MIGRATION_GUIDE.md): upgrading from v0.3.0 to v0.4.0 and from earlier releases, and migrating from Python TTP
- `source/`: the reference documentation (Sphinx, reStructuredText)
- [VIEWING_DOCS.md](VIEWING_DOCS.md): ways to read the documentation

The Sphinx documentation follows the structure of Python TTP's documentation, and notes where GoTTP differs.

## Building the Documentation

### Prerequisites

Install Sphinx and the ReadTheDocs theme:

```bash
pip install sphinx sphinx-rtd-theme
```

### Building HTML

From the `docs` directory:

```bash
cd docs
make html
```

The HTML output will be in `docs/_build/html/`.

### Building for ReadTheDocs

The documentation is configured to work with ReadTheDocs. Simply connect your repository to ReadTheDocs and it will build automatically.

## Documentation Structure

The documentation is organized to mirror the original Python TTP documentation structure while noting differences and enhancements in GoTTP:

- **Overview** - Introduction and feature comparison
- **Installation** - Installation instructions
- **Quick Start** - Getting started guide
- **Match Variables** - Match variable patterns, indicators, and functions
- **Groups** - Group attributes and functions
- **Inputs** - Input system and loaders
- **Outputs** - Output formatters and returners
- **Template Variables** - Variable system
- **Lookup Tables** - Lookup table system
- **Macro Tag** - Macro system (Starlark, JavaScript; `language="python"` macros don't run, #104)
- **Template Tag** - Template container
- **Extend Tag** - Template extension
- **Doc Tag** - Documentation tags
- **Forming Results Structure** - Result structure formation
- **Writing Templates** - Template writing guides
- **API Reference** - Go API documentation
- **Differences from Python TTP** - Feature parity and differences
- **Performance** - Performance characteristics and optimization

## Contributing

When adding or updating documentation:

1. Follow the existing RST format
2. Include examples where appropriate
3. Note any differences from Python TTP, and add them to `test/comparison/KNOWN_DIFFERENCES.md` (the two lists must agree)
4. Update the index.rst if adding new sections
5. Test the build locally before committing


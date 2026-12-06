/**
 * The Library panel's tree for a library arranged by command (ADR 0005,
 * #662), with no DOM: platform → command → its numbered templates and
 * schema revisions (each with the software versions that use it), its
 * samples per software version, and the platform's version lists.
 *
 * Everything here is read from the engine's load result (engineLoad:
 * commands, version_lists, parsers); nothing is decided. Library mode
 * renders the model (LibraryMode.renderTree).
 *
 * Runs in the browser (as window.LibraryTree) and under Node's test runner.
 */
(function (root) {
    'use strict';

    /** naturalLess orders software version folders as the engine does (9-0 before 10-0). */
    function naturalCompare(a, b) {
        const re = /(\d+)|(\D+)/g;
        const pa = String(a).match(re) || [];
        const pb = String(b).match(re) || [];
        for (let i = 0; i < Math.min(pa.length, pb.length); i++) {
            const x = pa[i];
            const y = pb[i];
            if (x === y) {
                continue;
            }
            const nx = /^\d+$/.test(x);
            const ny = /^\d+$/.test(y);
            if (nx && ny) {
                const d = BigInt(x) - BigInt(y);
                if (d !== 0n) {
                    return d < 0n ? -1 : 1;
                }
                return x.length - y.length;
            }
            return x < y ? -1 : 1;
        }
        return pa.length - pb.length;
    }

    /**
     * build makes the tree from the engine's load result: [{dir, name,
     * commands: [...], lists: [...]}], one per platform. A user of a
     * template or revision is {parser, folder, software_version}; the raw
     * software version comes from its version list.
     */
    function build(loaded) {
        if (!loaded) {
            return [];
        }
        const lists = loaded.version_lists || [];
        const raw = new Map(); // "<platform>/<folder>" → raw software version
        for (const l of lists) {
            raw.set(`${l.platform}/${l.folder}`, l.software_version);
        }
        const user = (id) => {
            const [plat, folder] = id.split('/');
            return { parser: id, folder, software_version: raw.get(`${plat}/${folder}`) || folder };
        };
        const parsers = new Set((loaded.parsers || []).map(p => p.parser.path));
        const out = [];
        for (const pl of loaded.platforms || []) {
            const commands = (loaded.commands || []).filter(c => c.platform === pl.path).map(c => ({
                dir: c.dir,
                stem: c.command_stem,
                title: c.command || c.name || c.command_stem,
                multi: !!(c.name || c.inputs),
                inputs: c.inputs || null,
                templates: (c.templates || []).map(t => ({
                    number: t.number,
                    ref: t.ref,
                    path: t.path,
                    schema: t.schema || 0,
                    generator: t.generator || '',
                    accepted: t.accepted || '',
                    humanEdited: !!t.human_edited,
                    users: (t.users || []).map(user),
                })),
                revisions: (c.revisions || []).map(r => ({
                    number: r.number,
                    path: r.path,
                    published: r.published ? r.published.date : '',
                    users: (r.users || []).map(user),
                })),
                versions: (c.versions || []).map(v => ({
                    folder: v.folder,
                    software_version: v.software_version,
                    // The parser this version's list names, when it
                    // loaded (else the tree shows it, unclickable).
                    parser: v.parser || '',
                    loaded: !!v.parser && parsers.has(v.parser),
                    template: v.template || 0,
                    schema: v.schema || 0,
                    samples: (v.samples || []).map(s => ({
                        name: s.name,
                        software_version: s.software_version,
                        version_source: s.version_source,
                        version_evidence: s.version_evidence || '',
                        version_input: s.version_input || '',
                        hardware: s.hardware || '',
                    })),
                })),
            }));
            const platformLists = lists.filter(l => l.platform === pl.path)
                .slice().sort((a, b) => naturalCompare(a.folder, b.folder))
                .map(l => ({
                    folder: l.folder,
                    path: l.path,
                    software_version: l.software_version,
                    based_on: l.based_on || '',
                    commands: Object.keys(l.commands || {}).sort().map(stem => ({ stem, template: l.commands[stem].template, schema: l.commands[stem].schema || 0 })),
                }));
            out.push({ dir: pl.path, name: pl.display_name || pl.platform, commands, lists: platformLists });
        }
        return out;
    }

    /** usersText names the software versions of a template's or revision's users. */
    function usersText(users) {
        if (!users || users.length === 0) {
            return 'used by no software version';
        }
        return `used by ${users.map(u => u.software_version).join(', ')}`;
    }

    /**
     * parserInfo is what the tree says of one parser (a software version's
     * parser of a command): {command, version, template, revision}, the
     * template and revision with their users; null when the parser isn't
     * in the tree.
     */
    function parserInfo(tree, id) {
        for (const pl of tree) {
            for (const c of pl.commands) {
                const v = c.versions.find(x => x.parser === id);
                if (!v) {
                    continue;
                }
                return {
                    command: c,
                    version: v,
                    template: c.templates.find(t => t.number === v.template) || null,
                    revision: v.schema ? (c.revisions.find(r => r.number === v.schema) || null) : null,
                };
            }
        }
        return null;
    }

    /** sampleInfo is one sample's metadata from command.yaml, or null. */
    function sampleInfo(tree, id, name) {
        const info = parserInfo(tree, id);
        return info ? (info.version.samples.find(s => s.name === name) || null) : null;
    }

    /** versionSourceText says how a sample's software version is known. */
    function versionSourceText(s) {
        switch (s.version_source) {
        case 'asserted':
            return 'asserted by a person';
        case 'evidence':
            return s.version_evidence ? `from version evidence (${s.version_evidence})` : 'from version evidence';
        case 'input':
            return s.version_input ? `from the ${s.version_input} capture` : 'from one of its captures';
        case 'unknown':
            return 'unknown';
        default:
            return s.version_source || 'not recorded';
        }
    }

    const api = { build, usersText, parserInfo, sampleInfo, versionSourceText, naturalCompare };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.LibraryTree = api;
    }
})(typeof window !== 'undefined' ? window : this);

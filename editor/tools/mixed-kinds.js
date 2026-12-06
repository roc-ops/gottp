// The mixed-kind detector (#594): a regression check for Generate's
// heuristic that finds output fields holding values of more than one kind
// (an address and a word, a number and an interface name), the mark of a
// row read one column off. It compares two runs of a corpus scan (base and
// head), parsing each command's samples with each template through the
// real engine (editor/gottp.wasm: run `make -C editor build` first).
//
//   node editor/tools/mixed-kinds.js --manifest <manifest.jsonl> \
//        --base <scanDir> --head <scanDir> [--keys <file>] [--json <out.json>]
//
// Its inputs are made outside this repository:
//   - The manifest is a JSON-lines file, one row per sample:
//     {id, platform, command, raw, expected}. raw is the path of the
//     sample's text; expected is the path of a YAML file whose
//     parsed_sample is the list of records the sample should parse to
//     (the layout of ntc-templates' tests). Samples of one platform and
//     command are one command, passed together, as Generate does.
//   - A scan directory is a run of the heuristic over those commands,
//     made with the generator under test (by a scan script kept outside
//     the repo): <scanDir>/templates/<platform>__<command>.ttp, one
//     generated template per command. A command with no file there has
//     no template.
// --keys is a file of <platform>__<command> lines to check; with none,
// the commands whose templates differ between base and head are checked.
// Reading the YAML needs python3 with PyYAML. Prints, per command whose
// mixed or foreign fields grew, the head's new fields, then the totals:
//   - mixed fields: a field holding two or more strong kinds;
//   - foreign kinds: kinds a field holds that the expected field it maps
//     to (record-aligned, by majority) never holds;
//   - new minority values: values of a field's minority kind that the
//     base's field of that name doesn't hold.
//
// The functions are exported for the tests (editor/test/mixed-kinds.test.js).
'use strict';
const fs = require('node:fs');
const path = require('node:path');

// A MAC: six pairs of hex digits (00:1b:21:3a:4f:01, 00-1b-…) or three
// groups of four (0050.56a1.0001); "01:02:03" is a time.
const MAC = /^([0-9a-fA-F]{2}([:-])[0-9a-fA-F]{2}(\2[0-9a-fA-F]{2}){4}|[0-9a-fA-F]{4}([.:-])[0-9a-fA-F]{4}\4[0-9a-fA-F]{4})$/;
const TIME = /^\d{1,2}:\d{2}(:\d{2}(\.\d+)?)?$/;
const IP4 = /^\d{1,3}(\.\d{1,3}){3}$/;
const IP6 = /^[0-9a-fA-F:]*::?[0-9a-fA-F:]+$/;
const PFX = /^(\d{1,3}(\.\d{1,3}){3}|[0-9a-fA-F:]+)\/\d{1,3}$/;
// An interface: two or more letters before its number (Gi0/1,
// Port-channel100, Bundle-Ether1.100); "a-1000" is a speed.
const IFC = /^[A-Za-z][A-Za-z_-]*[A-Za-z]\d+([/.:]\d+)*$/;
const NUM = /^[-+]?\d+(\.\d+)?%?$/;
// "other" (a value with a digit of no other kind) overlaps every kind, so
// it never makes a field mixed.
const STRONG = new Set(['mac', 'ip', 'prefix', 'iface', 'num', 'time', 'word']);

/** kind is a value's kind: mac, time, ip, prefix, num, iface, word or other; null when empty. */
function kind(x) {
    const v = String(x).trim();
    if (v === '' || ['none', 'null'].includes(v.toLowerCase())) return null;
    if (MAC.test(v)) return 'mac';
    if (TIME.test(v)) return 'time';
    if (IP4.test(v) || (IP6.test(v) && v.includes(':') && v.length > 3)) return 'ip';
    if (PFX.test(v)) return 'prefix';
    if (NUM.test(v)) return 'num';
    if (IFC.test(v)) return 'iface';
    if (!/\d/.test(v)) return 'word';
    return 'other';
}

const norm = v => String(v).trim();
const isObj = v => v !== null && typeof v === 'object';

/** records is an output's records: each object's scalar fields, keyed by path ("/group/field"). */
function records(x, p = '', out = []) {
    if (Array.isArray(x)) x.forEach(y => records(y, p, out));
    else if (isObj(x)) {
        const sc = {};
        Object.entries(x).forEach(([k, v]) => {
            if (!isObj(v) && norm(v) !== '') sc[p + '/' + k] = norm(v);
        });
        if (Object.keys(sc).length) out.push(sc);
        Object.entries(x).forEach(([k, v]) => {
            if (isObj(v)) records(v, p + '/' + k, out);
        });
    }
    return out;
}

/** expectedRecords is ntc's parsed_sample records, list values joined by a space. */
function expectedRecords(e) {
    return (e || []).map(r => {
        const d = {};
        Object.entries(r || {}).forEach(([k, v]) => {
            if (Array.isArray(v)) v = v.map(norm).join(' ');
            if (v !== null && v !== undefined && norm(v) !== '') d[k] = norm(v);
        });
        return d;
    });
}

const counts = xs => {
    const m = new Map();
    xs.forEach(x => m.set(x, (m.get(x) || 0) + 1));
    return m;
};
const common = (a, b) => {
    let n = 0;
    a.forEach((c, k) => (n += Math.min(c, b.get(k) || 0)));
    return n;
};

/**
 * analyse is a command's mixed and foreign fields. samples is
 * [{id, expected, output}]. Each output record is matched to the expected
 * record of its sample sharing most values (two or more); each output
 * field maps, by majority over those pairs, to the expected field whose
 * value it equals. Returns field → {kinds, map, ntcKinds, foreign, n, eg}
 * for the fields that are mixed or hold a foreign kind.
 */
function analyse(samples) {
    const vals = new Map();
    const ekinds = new Map();
    const pairs = [];
    samples.forEach(s => {
        const E = expectedRecords(s.expected);
        const O = records(s.output);
        E.forEach(e => Object.entries(e).forEach(([k, x]) => {
            if (!ekinds.has(k)) ekinds.set(k, new Map());
            const m = ekinds.get(k);
            const kk = kind(x);
            m.set(kk, (m.get(kk) || 0) + 1);
        }));
        O.forEach(o => {
            Object.entries(o).forEach(([f, v]) => {
                if (!vals.has(f)) vals.set(f, []);
                vals.get(f).push(v);
            });
            const ov = counts(Object.values(o));
            let best = null;
            let bs = 1;
            E.forEach(e => {
                const sc = common(counts(Object.values(e)), ov);
                if (sc > bs) {
                    bs = sc;
                    best = e;
                }
            });
            if (best) pairs.push([o, best]);
        });
    });
    const tally = new Map();
    pairs.forEach(([o, e]) => Object.entries(o).forEach(([f, v]) => Object.entries(e).forEach(([k, x]) => {
        if (x !== v) return;
        if (!tally.has(f)) tally.set(f, new Map());
        tally.get(f).set(k, (tally.get(f).get(k) || 0) + 1);
    })));
    // (Ties go to the expected field seen first, as Counter.most_common.)
    const map = new Map([...tally].map(([f, t]) => [f, [...t].reduce((a, b) => (b[1] > a[1] ? b : a))[0]]));
    const res = {};
    vals.forEach((vs, f) => {
        const kc = counts(vs.map(kind));
        const strong = [...kc.keys()].filter(k => STRONG.has(k));
        const foreign = {};
        if (map.has(f)) {
            const ok = new Set([...ekinds.get(map.get(f)).keys()].filter(Boolean));
            strong.forEach(k => {
                if (ok.has(k) || (k !== 'word' && ok.has('other'))) return;
                foreign[k] = vs.filter(v => kind(v) === k).slice(0, 4);
            });
        }
        if (strong.length < 2 && Object.keys(foreign).length === 0) return;
        res[f] = {
            kinds: Object.fromEntries([...kc].map(([k, c]) => [String(k), c])),
            map: map.get(f) || null,
            ntcKinds: map.has(f) ? Object.fromEntries([...ekinds.get(map.get(f))].map(([k, c]) => [String(k), c])) : null,
            foreign,
            n: vs.length,
            eg: Object.fromEntries(strong.map(k => [k, vs.filter(v => kind(v) === k).slice(0, 3)])),
        };
    });
    return res;
}

/** leafKinds is field name (the last path segment) → kind → set of values, over every sample's output. */
function leafKinds(samples) {
    const out = new Map();
    samples.forEach(s => records(s.output).forEach(o => Object.entries(o).forEach(([f, v]) => {
        const n = f.split('/').pop();
        if (!out.has(n)) out.set(n, new Map());
        const k = kind(v);
        if (!out.get(n).has(k)) out.get(n).set(k, new Set());
        out.get(n).get(k).add(v);
    })));
    return out;
}

/**
 * newMinority is the head's values of a field's minority kinds that the
 * base's field of the same name doesn't hold: [{field, major, kind, values, n}].
 */
function newMinority(base, head) {
    const lb = leafKinds(base);
    const rep = [];
    leafKinds(head).forEach((kk, f) => {
        const strong = [...kk.keys()].filter(k => STRONG.has(k));
        if (strong.length < 2) return;
        const major = strong.reduce((a, b) => (kk.get(b).size > kk.get(a).size ? b : a));
        strong.forEach(k => {
            if (k === major) return;
            const had = (lb.get(f) && lb.get(f).get(k)) || new Set();
            const fresh = [...kk.get(k)].filter(v => !had.has(v)).sort();
            if (fresh.length) rep.push({ field: f, major, kind: k, values: fresh.slice(0, 4), n: fresh.length });
        });
    });
    return rep;
}

const mixedCount = r => Object.values(r).filter(x => Object.keys(x.kinds).filter(k => STRONG.has(k)).length >= 2).length;
const foreignCount = r => Object.values(r).filter(x => Object.keys(x.foreign).length > 0).length;

/** compare is one command's report: base and head analyses, counts and the head's new fields and values. */
function compare(base, head) {
    const b = analyse(base);
    const h = analyse(head);
    const fresh = Object.entries(h).filter(([, r]) => !Object.values(b).some(q => q.map === r.map && sameKeys(q.kinds, r.kinds)));
    return {
        mixed: [mixedCount(b), mixedCount(h)],
        foreign: [foreignCount(b), foreignCount(h)],
        newFields: Object.fromEntries(fresh),
        newValues: newMinority(base, head),
    };
}
const sameKeys = (a, b) => {
    const x = Object.keys(a).sort();
    const y = Object.keys(b).sort();
    return x.length === y.length && x.every((k, i) => k === y[i]);
};

function arg(name, def) {
    const i = process.argv.indexOf('--' + name);
    return i >= 0 ? process.argv[i + 1] : def;
}

async function main() {
    const { execFileSync } = require('node:child_process');
    const gc = require('../js/generate-core.js');
    const { engine } = require('../test/engine.js');
    const BASE = arg('base');
    const HEAD = arg('head');
    const MANIFEST = arg('manifest');
    if (!MANIFEST || !BASE || !HEAD) {
        console.error('usage: node editor/tools/mixed-kinds.js --manifest <manifest.jsonl> --base <scanDir> --head <scanDir> [--keys <file>] [--json <out>]');
        process.exit(2);
    }
    const rows = fs.readFileSync(MANIFEST, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l));
    const by = new Map();
    rows.sort((a, b) => a.id.localeCompare(b.id)).forEach(r => {
        const k = `${r.platform}__${r.command}`;
        if (!by.has(k)) by.set(k, []);
        by.get(k).push(r);
    });
    const tpl = (dir, k) => {
        const f = path.join(dir, 'templates', k + '.ttp');
        return fs.existsSync(f) ? fs.readFileSync(f, 'utf8') : '';
    };
    const keys = arg('keys') ? fs.readFileSync(arg('keys'), 'utf8').split('\n').map(s => s.trim()).filter(Boolean) : [...by.keys()].filter(k => tpl(BASE, k) !== tpl(HEAD, k));
    const paths = [...new Set(keys.flatMap(k => (by.get(k) || []).map(r => r.expected)))];
    const py = 'import sys,json,yaml\nout={}\nfor p in json.load(sys.stdin):\n  try:\n    d=yaml.safe_load(open(p))\n    out[p]=(d or {}).get("parsed_sample") or []\n  except Exception: out[p]=[]\njson.dump(out,sys.stdout,default=str)';
    const exp = JSON.parse(execFileSync('python3', ['-I', '-c', py], { input: JSON.stringify(paths), maxBuffer: 1 << 30 }).toString());
    const { bridge } = await engine();
    const run = async (t, rs) => {
        if (!t) return [];
        const samples = rs.map(r => ({ name: r.id.toLowerCase().replace(/[^a-z0-9._-]+/g, '-'), text: fs.readFileSync(r.raw, 'utf8') }));
        let out;
        try {
            out = await gc.checkCandidate(bridge, { samples }, t, { generator: 'heuristic' });
        } catch (e) {
            return [];
        }
        return rs.map((r, i) => ({ id: r.id, expected: exp[r.expected], output: (out.samples.find(s => s.sample === samples[i].name) || {}).output }));
    };
    const report = {};
    const tot = { mixed: [0, 0], foreign: [0, 0], newValues: 0, commands: 0 };
    for (const k of keys) {
        const rs = by.get(k);
        if (!rs) continue;
        const c = compare(await run(tpl(BASE, k), rs), await run(tpl(HEAD, k), rs));
        report[k] = c;
        tot.commands++;
        [0, 1].forEach(i => {
            tot.mixed[i] += c.mixed[i];
            tot.foreign[i] += c.foreign[i];
        });
        tot.newValues += c.newValues.reduce((n, x) => n + x.n, 0);
        if (c.mixed[1] > c.mixed[0] || c.foreign[1] > c.foreign[0] || c.newValues.length) {
            console.log(`## ${k}: mixed ${c.mixed[0]} -> ${c.mixed[1]}, foreign ${c.foreign[0]} -> ${c.foreign[1]}`);
            Object.entries(c.newFields).forEach(([f, r]) => console.log(`   ${f} kinds=${JSON.stringify(r.kinds)} map=${r.map} foreign=${JSON.stringify(r.foreign)} eg=${JSON.stringify(r.eg)}`));
            c.newValues.forEach(x => console.log(`   new ${x.kind} values in ${x.field} (mostly ${x.major}): ${x.values.join(', ')}${x.n > x.values.length ? ` (+${x.n - x.values.length})` : ''}`));
        }
    }
    console.log(`commands ${tot.commands}; mixed fields base ${tot.mixed[0]} head ${tot.mixed[1]}; foreign fields base ${tot.foreign[0]} head ${tot.foreign[1]}; new minority values ${tot.newValues}`);
    if (arg('json')) fs.writeFileSync(arg('json'), JSON.stringify({ total: tot, commands: report }, null, 1));
    process.exit(0);
}

module.exports = { kind, records, expectedRecords, analyse, newMinority, compare };
if (require.main === module) main();

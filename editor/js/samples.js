/**
 * Sample sets (#585): the samples of one scratch pad input.
 *
 * An input is one command or source; its samples are captures of that
 * command, as a parser library keeps several samples of one command. Each
 * sample is parsed on its own, with its own output and problems, and
 * Generate and gate 1 read an input's samples as one sample set, as they
 * read a library parser's samples.
 *
 * A sample set is {samples: [{name, text}], active}: the samples in order
 * (never empty) and the index of the one the Input pane shows. The scratch
 * pad's sets are a map {input: set}, in tab order.
 *
 * Saved workspaces. A workspace keeps, as before, inputs: {input: text},
 * each input's shown sample, so a page from before sample sets opens it
 * with that sample in each tab. It adds inputSamples: {input: {samples:
 * [{name, text}], active}} for each input that has more than one sample
 * (or one not named sample-1), with the shown sample's text left out
 * (null): it is inputs[input]. A workspace with no inputSamples (every
 * workspace saved before #585) opens as one sample per input.
 *
 * Every function here is pure and returns new objects. Loaded as a plain
 * script in the editor (window.EditorSamples) and as a CommonJS module by
 * editor/test/samples.test.js.
 */
(function (root) {
    'use strict';

    const DEFAULT_SAMPLE = 'sample-1';
    const has = (o, k) => Object.prototype.hasOwnProperty.call(o, k);

    /** The error text for a sample name in an input, or null when it is good. current is the sample being renamed. */
    function validateSampleName(name, existing, current) {
        const n = typeof name === 'string' ? name : '';
        if (n.trim() === '') {
            return 'Name is empty';
        }
        if (n.trim() !== n) {
            return 'Name has leading or trailing spaces';
        }
        // input/sample is how the tools and Problems name a sample.
        if (n.includes('/')) {
            return 'Name can\'t contain /';
        }
        if (n !== current && (existing || []).includes(n)) {
            return `This input already has a sample named ${n}`;
        }
        return null;
    }

    /** The smallest unused sample-<n>, n ≥ 1. */
    function nextSampleName(existing) {
        const have = new Set(existing || []);
        let n = 1;
        while (have.has(`sample-${n}`)) {
            n++;
        }
        return `sample-${n}`;
    }

    /** A set of one sample holding text. */
    function singleSet(text) {
        return { samples: [{ name: DEFAULT_SAMPLE, text: typeof text === 'string' ? text : '' }], active: 0 };
    }

    /** A deep copy of a set, repaired: string texts, unique non-empty names, a valid active index. */
    function cleanSet(set) {
        const out = [];
        const used = new Set();
        for (const s of (set && Array.isArray(set.samples)) ? set.samples : []) {
            if (!s || typeof s !== 'object') {
                continue;
            }
            let name = typeof s.name === 'string' && validateSampleName(s.name, []) === null ? s.name : '';
            if (name === '' || used.has(name)) {
                name = nextSampleName(used);
            }
            used.add(name);
            out.push({ name, text: typeof s.text === 'string' ? s.text : '' });
        }
        if (out.length === 0) {
            return singleSet('');
        }
        const a = set && Number.isInteger(set.active) && set.active >= 0 && set.active < out.length ? set.active : 0;
        return { samples: out, active: a };
    }

    /** The sample names of a set, in order. */
    function sampleNames(set) {
        return set.samples.map(s => s.name);
    }

    /** The index of the named sample, or -1. */
    function indexOfSample(set, name) {
        return set.samples.findIndex(s => s.name === name);
    }

    /** The text the Input pane shows for a set: its active sample's. */
    function activeText(set) {
        return set.samples[set.active].text;
    }

    /** {input: shown sample's text}: what the engine parses for the main output. */
    function selectedTexts(sets) {
        const out = {};
        for (const [k, set] of Object.entries(sets || {})) {
            out[k] = activeText(set);
        }
        return out;
    }

    /** A copy of the set with its active sample's text replaced. */
    function withActiveText(set, text) {
        const c = cleanSet(set);
        c.samples[c.active].text = text;
        return c;
    }

    // ---- Sample actions ---------------------------------------------------

    /** addSample: a new sample after the last, shown. {set, name}. */
    function addSample(set, text, name) {
        const c = cleanSet(set);
        const n = name && validateSampleName(name, sampleNames(c)) === null ? name : nextSampleName(sampleNames(c));
        c.samples.push({ name: n, text: typeof text === 'string' ? text : '' });
        c.active = c.samples.length - 1;
        return { set: c, name: n };
    }

    /** renameSample: the sample at i renamed to; throws with the reason when the name is bad. */
    function renameSample(set, i, to) {
        const c = cleanSet(set);
        const err = validateSampleName(to, sampleNames(c), c.samples[i] && c.samples[i].name);
        if (err) {
            throw new Error(err);
        }
        c.samples[i].name = to;
        return c;
    }

    /** removeSample: the sample at i removed; the last sample can't be. The shown one stays shown, or its neighbour. */
    function removeSample(set, i) {
        const c = cleanSet(set);
        if (c.samples.length <= 1) {
            throw new Error('The last sample of an input can\'t be deleted');
        }
        if (i < 0 || i >= c.samples.length) {
            return c;
        }
        c.samples.splice(i, 1);
        if (c.active > i || c.active >= c.samples.length) {
            c.active--;
        }
        return c;
    }

    /** moveSample: the sample at from moved to index to; the shown sample stays shown. */
    function moveSample(set, from, to) {
        const c = cleanSet(set);
        const n = c.samples.length;
        if (from < 0 || from >= n || to < 0 || to >= n || from === to) {
            return c;
        }
        const shown = c.samples[c.active];
        const [s] = c.samples.splice(from, 1);
        c.samples.splice(to, 0, s);
        c.active = c.samples.indexOf(shown);
        return c;
    }

    // ---- Saved workspaces -----------------------------------------------

    /**
     * setsFromSaved reads a saved workspace's inputs (normalized, as
     * EditorInputs.normalizeSavedInputs gives them) and inputSamples into
     * sets: inputs gives the inputs and their order, and each input's
     * shown text (it wins over inputSamples, so a file an older page or a
     * person changed keeps that change); inputSamples, where it has a good
     * entry for an input, its other samples. Never throws.
     */
    function setsFromSaved(inputs, inputSamples) {
        const out = {};
        const extra = inputSamples && typeof inputSamples === 'object' && !Array.isArray(inputSamples) ? inputSamples : {};
        for (const [name, text] of Object.entries(inputs || {})) {
            const raw = has(extra, name) ? extra[name] : null;
            if (!raw || typeof raw !== 'object' || !Array.isArray(raw.samples) || raw.samples.length === 0) {
                out[name] = singleSet(text);
                continue;
            }
            out[name] = mergeShown(raw, typeof text === 'string' ? text : '');
        }
        return out;
    }

    /**
     * mergeShown puts an input's shown text (inputs[name]) into its saved
     * set, keeping every text the set stores, whatever state it is in
     * (#585 review S2): the shown sample is the active one when active is
     * a good index, else the one sample whose text is null (the shown one
     * is saved as null), else one that already holds the shown text. That
     * sample gets the shown text when its own is null or the same; when it
     * stores another text, or there is no such sample, the shown text is
     * added as a sample of its own, and shown.
     */
    function mergeShown(raw, text) {
        // The stored samples that are objects, each with its index in raw.
        const kept = [];
        raw.samples.forEach((x, i) => {
            if (x && typeof x === 'object') {
                kept.push({ i, name: x.name, text: typeof x.text === 'string' ? x.text : null });
            }
        });
        const c = cleanSet({ samples: kept.map(k => ({ name: k.name, text: k.text === null ? '' : k.text })), active: 0 });
        const textOf = kept.map(k => k.text);
        let a = Number.isInteger(raw.active) ? kept.findIndex(k => k.i === raw.active) : -1;
        if (a < 0) {
            // A broken set: the shown slot is the one null text, or a
            // sample holding the shown text. Its other empty slots (null or
            // '') hold nothing, so they go rather than become empty
            // samples; every sample with text stays.
            const nulls = textOf.map((t, i) => (t === null ? i : -1)).filter(i => i >= 0);
            a = nulls.length === 1 ? nulls[0] : textOf.indexOf(text);
            const keep = c.samples.map((x, i) => i === a || (textOf[i] !== null && textOf[i] !== ''));
            c.samples = c.samples.filter((x, i) => keep[i]);
            const kt = textOf.filter((t, i) => keep[i]);
            a = a >= 0 ? keep.slice(0, a).filter(Boolean).length : -1;
            textOf.length = 0;
            textOf.push(...kt);
        }
        if (a >= 0 && (textOf[a] === null || textOf[a] === text)) {
            c.samples[a].text = text;
            c.active = a;
            return c;
        }
        c.samples.push({ name: nextSampleName(sampleNames(c)), text });
        c.active = c.samples.length - 1;
        return c;
    }

    /**
     * savedFromSets is the other way: {inputs, inputSamples}. inputs is
     * each input's shown text (what pages from before #585 read);
     * inputSamples has an entry only for an input with more than one
     * sample or a sample not named sample-1, with the shown sample's text
     * null (it is in inputs). With every input a lone sample-1, there is
     * no inputSamples: the workspace is as it was before #585.
     */
    function savedFromSets(sets) {
        const inputs = {};
        const inputSamples = {};
        for (const [name, set] of Object.entries(sets || {})) {
            const c = cleanSet(set);
            inputs[name] = activeText(c);
            if (c.samples.length > 1 || c.samples[0].name !== DEFAULT_SAMPLE) {
                inputSamples[name] = {
                    samples: c.samples.map((s, i) => ({ name: s.name, text: i === c.active ? null : s.text })),
                    active: c.active,
                };
            }
        }
        return Object.keys(inputSamples).length ? { inputs, inputSamples } : { inputs };
    }

    // ---- A backup older pages never touch (#585 review S1) ---------------

    /** hashText is a short, stable hash of a text (cyrb53), to tell whether a shown text changed. */
    function hashText(str) {
        let h1 = 0xdeadbeef;
        let h2 = 0x41c6ce57;
        const t = String(str);
        for (let i = 0; i < t.length; i++) {
            const ch = t.charCodeAt(i);
            h1 = Math.imul(h1 ^ ch, 2654435761);
            h2 = Math.imul(h2 ^ ch, 1597334677);
        }
        h1 = Math.imul(h1 ^ (h1 >>> 16), 2246822507) ^ Math.imul(h2 ^ (h2 >>> 13), 3266489909);
        h2 = Math.imul(h2 ^ (h2 >>> 16), 2246822507) ^ Math.imul(h1 ^ (h1 >>> 13), 3266489909);
        return (4294967296 * (2097151 & h2) + (h1 >>> 0)).toString(36);
    }

    /**
     * backupEntries is each input with several samples, as the backup
     * keeps it: {input: {samples: [{name, text}] (every text, the shown
     * one's too, so an edit an older page makes loses nothing), active,
     * shown: hash of the shown text}}.
     */
    function backupEntries(sets) {
        const out = {};
        for (const [name, set] of Object.entries(sets || {})) {
            const c = cleanSet(set);
            if (c.samples.length > 1) {
                out[name] = { samples: c.samples.map(x => ({ name: x.name, text: x.text })), active: c.active, shown: hashText(activeText(c)) };
            }
        }
        return out;
    }

    /** goodEntry: a backup entry that can be restored. */
    function goodEntry(e) {
        return !!(e && typeof e === 'object' && Array.isArray(e.samples) && e.samples.length > 1
            && e.samples.every(x => x && typeof x === 'object' && typeof x.text === 'string'));
    }

    /**
     * nextBackup is the backup a save writes (app.js SAMPLES_BACKUP_KEY,
     * which pages from before #585 never write; #585 review S1):
     * {stamp, inputs, pending}. stamp is also written in the saved state
     * (samplesStamp), so a load can tell whether this page wrote the state
     * last. inputs is the live inputs' samples (backupEntries). pending
     * is the offers not yet answered (pendingOf), kept from prev until
     * Restore or Discard answers them, or until the live state holds that
     * input's samples again: a save never drops an entry that wasn't
     * offered and answered.
     */
    function nextBackup(prev, sets, stamp) {
        const inputs = backupEntries(sets);
        const pending = {};
        const old = prev && typeof prev === 'object' && prev.pending && typeof prev.pending === 'object' ? prev.pending : {};
        for (const [name, e] of Object.entries(old)) {
            if (!has(inputs, name) && goodEntry(e)) {
                pending[name] = e;
            }
        }
        return { stamp, inputs, pending };
    }

    /**
     * sampleOffers is what a load offers back from the backup, per input:
     * every pending entry, and, when another page wrote the saved state
     * last (its samplesStamp isn't the backup's), every backed-up input
     * whose samples the state doesn't hold. An offer is {from, into,
     * samples, active, shown, changed, renamed}: into is the input it
     * restores into, from itself when that input is still there (changed:
     * its shown text isn't the one backed up; Restore keeps the current
     * text as the shown sample), or a new input of that name when it is
     * gone (renamed or deleted by the other page). state is the saved
     * state ({inputs, inputSamples, samplesStamp}).
     */
    function sampleOffers(state, backup) {
        if (!backup || typeof backup !== 'object') {
            return [];
        }
        const st = state && typeof state === 'object' ? state : {};
        const inputs = st.inputs && typeof st.inputs === 'object' ? st.inputs : {};
        const saved = st.inputSamples && typeof st.inputSamples === 'object' ? st.inputSamples : {};
        const holds = name => has(saved, name) && saved[name] && Array.isArray(saved[name].samples) && saved[name].samples.length > 1;
        const cands = {};
        const stale = !backup.stamp || backup.stamp !== st.samplesStamp;
        if (stale && backup.inputs && typeof backup.inputs === 'object') {
            Object.assign(cands, backup.inputs);
        }
        if (backup.pending && typeof backup.pending === 'object') {
            Object.assign(cands, backup.pending);
        }
        const out = [];
        for (const [name, e] of Object.entries(cands)) {
            if (!goodEntry(e) || holds(name)) {
                continue;
            }
            const here = has(inputs, name) && typeof inputs[name] === 'string';
            out.push({
                from: name, into: name, samples: e.samples, active: e.active, shown: e.shown,
                changed: here && hashText(inputs[name]) !== e.shown, renamed: !here,
            });
        }
        return out;
    }

    /** pendingOf is the backup's pending entries for offers. */
    function pendingOf(offers) {
        const out = {};
        for (const o of offers || []) {
            out[o.from] = { samples: o.samples, active: o.active, shown: o.shown };
        }
        return out;
    }

    /**
     * applyOffers restores offers into sets: an input still there gets its
     * backed-up samples, its current text kept as its shown sample (the
     * one holding that text, or a new sample of its own); one that is gone
     * comes back as a new input, last, as it was backed up.
     */
    function applyOffers(sets, offers) {
        const out = {};
        for (const [k, v] of Object.entries(sets || {})) {
            out[k] = cleanSet(v);
        }
        for (const o of offers || []) {
            const set = cleanSet({ samples: o.samples, active: o.active });
            if (has(out, o.into)) {
                out[o.into] = mergeShown({ samples: set.samples, active: -1 }, activeText(out[o.into]));
            } else {
                out[o.into] = set;
            }
        }
        return out;
    }

    // ---- Same-command inputs into one input's samples (#567, #585) -------

    /** A sample name made from an input name: its '/' made '-'. */
    function nameFromInput(input) {
        return String(input).replace(/\//g, '-') || DEFAULT_SAMPLE;
    }

    /**
     * moveIntoSamples moves the inputs named in group (two or more, in tab
     * order) into the first one as samples: each capture becomes one
     * sample, its text unchanged, and the other inputs go. The first
     * input's own samples come first; a lone sample-1 is renamed after
     * its input. Each moved sample is named after the input it came from
     * (input-sample when that input had several), made unique with -2,
     * -3, … The shown sample stays the first input's.
     * Returns {sets, target, moved: [{from, sample, name}]}; the sets it
     * was given are its undo.
     */
    function moveIntoSamples(sets, group) {
        const names = (group || []).filter(n => has(sets || {}, n));
        if (names.length < 2) {
            throw new Error('Moving into samples needs two or more inputs');
        }
        const target = names[0];
        const t = cleanSet(sets[target]);
        if (t.samples.length === 1 && t.samples[0].name === DEFAULT_SAMPLE) {
            t.samples[0].name = nameFromInput(target);
        }
        const used = new Set(sampleNames(t));
        const unique = (base) => {
            let n = base;
            for (let i = 2; used.has(n); i++) {
                n = `${base}-${i}`;
            }
            used.add(n);
            return n;
        };
        const moved = [];
        for (const from of names.slice(1)) {
            const s = cleanSet(sets[from]);
            for (const sample of s.samples) {
                const base = s.samples.length === 1 ? nameFromInput(from) : `${nameFromInput(from)}-${sample.name}`;
                const name = unique(base);
                t.samples.push({ name, text: sample.text });
                moved.push({ from, sample: sample.name, name });
            }
        }
        const gone = new Set(names.slice(1));
        const out = {};
        for (const [k, v] of Object.entries(sets)) {
            if (k === target) {
                out[k] = t;
            } else if (!gone.has(k)) {
                out[k] = cleanSet(v);
            }
        }
        return { sets: out, target, moved };
    }

    // ---- Generate and gate 1 --------------------------------------------

    /**
     * sampleSetOf is the scratch pad's sets as one list of samples for
     * Generate and gate 1, in tab order and each input's sample order:
     * [{name, input, sample, text}]. A lone sample goes by its input's
     * name, as each input did before #585; an input's several samples by
     * input-sample. Blank samples are left out.
     */
    function sampleSetOf(sets) {
        const out = [];
        for (const [input, set] of Object.entries(sets || {})) {
            const c = cleanSet(set);
            for (const s of c.samples) {
                if (String(s.text || '').trim() === '') {
                    continue;
                }
                out.push({ name: c.samples.length === 1 ? input : `${input}-${s.name}`, input, sample: s.name, text: s.text });
            }
        }
        return out;
    }

    /** sampleLabel names a sample where one is meant: input/sample, or just input when it has one sample. */
    function sampleLabel(input, sample, count) {
        return count > 1 && sample ? `${input}/${sample}` : input;
    }

    const api = {
        DEFAULT_SAMPLE,
        validateSampleName,
        nextSampleName,
        singleSet,
        cleanSet,
        sampleNames,
        indexOfSample,
        activeText,
        selectedTexts,
        withActiveText,
        addSample,
        renameSample,
        removeSample,
        moveSample,
        setsFromSaved,
        savedFromSets,
        hashText,
        nextBackup,
        sampleOffers,
        pendingOf,
        applyOffers,
        moveIntoSamples,
        sampleSetOf,
        sampleLabel,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorSamples = api;
    }
})(typeof window !== 'undefined' ? window : this);

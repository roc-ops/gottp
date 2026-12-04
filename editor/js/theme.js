/**
 * The editor's light and dark themes (#573).
 *
 * The person picks System (the default), Light or Dark in Settings; System
 * follows the browser's prefers-color-scheme and switches when it does. The
 * choice is saved with the editor options (gottp-editor-options, "theme").
 *
 * A theme is applied as data-theme="light" or "dark" on the <html> element
 * (css/main.css has each theme's variables), the Monaco theme of that name
 * (MONACO_THEMES: vs / vs-dark with the TTP syntax colours tuned for each),
 * the browser's theme-color, and the theme's highlight palette
 * (highlight-colors.js).
 *
 * Loaded in <head>, before the stylesheet paints, so the page starts in the
 * saved theme; as a CommonJS module by editor/test/theme.test.js.
 */
(function (root) {
    'use strict';

    /** The choices in Settings → Appearance → Theme. */
    const THEME_PREFERENCES = Object.freeze(['system', 'light', 'dark']);

    /** The key the editor options are saved under (app.js saveStateToStorage). */
    const OPTIONS_KEY = 'gottp-editor-options';

    /** pref when it is one of THEME_PREFERENCES, else "system". */
    function normalizePreference(pref) {
        return THEME_PREFERENCES.includes(pref) ? pref : 'system';
    }

    /**
     * The theme drawn for a preference: "light" or "dark". System gives
     * light when the browser prefers light, else dark (the editor's look
     * before #573).
     */
    function resolveTheme(pref, prefersLight) {
        const p = normalizePreference(pref);
        if (p === 'system') {
            return prefersLight ? 'light' : 'dark';
        }
        return p;
    }

    /** The saved theme preference in the editor options' JSON, or "system". */
    function readStoredPreference(raw) {
        try {
            const o = raw ? JSON.parse(raw) : null;
            return normalizePreference(o && typeof o === 'object' ? o.theme : undefined);
        } catch (e) {
            return 'system';
        }
    }

    /** The browser chrome colour (meta theme-color) of each theme. */
    const META_THEME_COLORS = Object.freeze({ dark: '#1e2327', light: '#f3f3f3' });

    /**
     * Monaco themes, one per editor theme, named gottp-<theme>. Each keeps
     * its base's colours (JSON in the output, the editor's chrome) and sets
     * the editor's background and text (highlight-colors.js THEMES) and the
     * TTP grammar's tokens (monaco-config.js ttpLanguageDefinition), each at
     * 4.5:1 or more on the background, as are the bracket-pair colours
     * (editor/test/theme.test.js). The
     * keyword colour is also css/main.css's --syntax-keyword, for the short
     * tags app.js colours by decoration.
     */
    /**
     * Each theme's Ctrl/⌘F match colours (#573): the current match, the
     * other matches, and the current match's border. Monaco draws them
     * over the source-map highlights (highlight-colors.js DECORATION_Z),
     * so they are opaque and picked to differ from every highlight stack
     * by OKLab ΔE 0.035 or more, as seen and under the colour-blindness
     * simulations, with every text colour at 4.5:1 or more on them
     * (editor/test/palette-check.js checkFind).
     */
    const FIND_MATCHES = Object.freeze({
        dark: Object.freeze({ current: '#472400', other: '#120900', border: '#ffb454' }),
        light: Object.freeze({ current: '#f7ea3c', other: '#d4fc9c', border: '#8a5a00' }),
    });

    const MONACO_THEMES = Object.freeze({
        dark: Object.freeze({
            base: 'vs-dark',
            inherit: true,
            rules: [
                { token: 'keyword.ttp', foreground: '569cd6' },
                { token: 'variable.ttp', foreground: '9cdcfe' },
                // #73a35e, not vs-dark's #6a9955: 4.5:1 on the current
                // find match too (#6a9955 is 4.14:1 there).
                { token: 'comment.ttp', foreground: '73a35e' },
                { token: 'text.ttp', foreground: 'd4d4d4' },
            ],
            colors: {
                'editor.background': '#1e1e1e',
                'editor.foreground': '#d4d4d4',
                'editorGutter.background': '#1e1e1e',
                // vs-dark's unexpected-bracket red (#ff1212 at 80%) is
                // 3.06:1 here; this keeps 4.5:1.
                'editorBracketHighlight.unexpectedBracket.foreground': '#f48771',
                // Ctrl/⌘F's matches, drawn over every source-map highlight:
                // opaque, so each stands out from every stack (vs-dark's
                // #515c6a current match was ΔE 0.003 from the deepest),
                // with the current one boxed (FIND_MATCHES).
                'editor.findMatchBackground': FIND_MATCHES.dark.current,
                'editor.findMatchHighlightBackground': FIND_MATCHES.dark.other,
                'editor.findMatchBorder': FIND_MATCHES.dark.border,
            },
        }),
        light: Object.freeze({
            base: 'vs',
            inherit: true,
            rules: [
                { token: 'keyword.ttp', foreground: '0000ff' },
                { token: 'variable.ttp', foreground: '001080' },
                // #007000, not vs's #008000: 4.5:1 on the current find
                // match too (#008000 is 4.11:1 there).
                { token: 'comment.ttp', foreground: '007000' },
                { token: 'text.ttp', foreground: '1f1f1f' },
                // The output's JSON numbers: vs's #098658 is 4.52:1 on
                // white and 3.68:1 on the current find match.
                { token: 'number.json', foreground: '08704a' },
            ],
            colors: {
                'editor.background': '#ffffff',
                'editor.foreground': '#1f1f1f',
                'editorGutter.background': '#ffffff',
                // vs's second bracket-pair colour (#319331) is 3.96:1 on
                // white, and its unexpected-bracket red (#ff1212 at 80%)
                // 3.45:1; these keep 4.5:1, on the find matches too.
                'editorBracketHighlight.foreground2': '#1f6f1f',
                'editorBracketHighlight.unexpectedBracket.foreground': '#c42b1c',
                // Ctrl/⌘F's matches, drawn over every source-map highlight:
                // opaque, so each stands out from every stack (vs's #a8ac94
                // current match was ΔE 0.022 from the deepest), with the
                // current one boxed (FIND_MATCHES).
                'editor.findMatchBackground': FIND_MATCHES.light.current,
                'editor.findMatchHighlightBackground': FIND_MATCHES.light.other,
                'editor.findMatchBorder': FIND_MATCHES.light.border,
            },
        }),
    });

    /** The Monaco theme name for a theme ("light" or "dark"). */
    function monacoThemeName(theme) {
        return theme === 'light' ? 'gottp-light' : 'gottp-dark';
    }

    /** Defines MONACO_THEMES in monaco (once Monaco has loaded). */
    function defineMonacoThemes(monaco) {
        for (const [theme, def] of Object.entries(MONACO_THEMES)) {
            monaco.editor.defineTheme(monacoThemeName(theme), {
                base: def.base,
                inherit: def.inherit,
                rules: def.rules.map(r => ({ ...r })),
                colors: { ...def.colors },
            });
        }
    }

    /**
     * Marks doc with theme: data-theme on <html> (the stylesheet's
     * variables), color-scheme (form controls and scrollbars) and the
     * theme-color meta.
     */
    function applyDocumentTheme(doc, theme) {
        const t = theme === 'light' ? 'light' : 'dark';
        doc.documentElement.dataset.theme = t;
        doc.documentElement.style.colorScheme = t;
        const meta = doc.querySelector && doc.querySelector('meta[name="theme-color"]');
        if (meta) {
            meta.setAttribute('content', META_THEME_COLORS[t]);
        }
        return t;
    }

    /** The media query System follows. */
    const LIGHT_QUERY = '(prefers-color-scheme: light)';

    /** Whether win's browser prefers a light scheme. */
    function prefersLight(win) {
        try {
            return !!(win && win.matchMedia && win.matchMedia(LIGHT_QUERY).matches);
        } catch (e) {
            return false;
        }
    }

    /**
     * Calls onChange whenever win's preferred scheme changes; returns a
     * function that stops it.
     */
    function watchSystemTheme(win, onChange) {
        if (!win || !win.matchMedia) {
            return () => {};
        }
        const mq = win.matchMedia(LIGHT_QUERY);
        const handler = () => onChange();
        if (mq.addEventListener) {
            mq.addEventListener('change', handler);
            return () => mq.removeEventListener('change', handler);
        }
        mq.addListener(handler); // older Safari
        return () => mq.removeListener(handler);
    }

    const api = {
        THEME_PREFERENCES,
        OPTIONS_KEY,
        META_THEME_COLORS,
        FIND_MATCHES,
        MONACO_THEMES,
        normalizePreference,
        resolveTheme,
        readStoredPreference,
        monacoThemeName,
        defineMonacoThemes,
        applyDocumentTheme,
        prefersLight,
        watchSystemTheme,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorTheme = api;
        // Before the first paint: the saved theme, so the page doesn't
        // flash dark before app.js loads.
        try {
            let raw = null;
            try {
                raw = root.localStorage.getItem(OPTIONS_KEY);
            } catch (e) {
                raw = null;
            }
            applyDocumentTheme(root.document, resolveTheme(readStoredPreference(raw), prefersLight(root)));
        } catch (e) {
            // no document (a worker): nothing to mark
        }
    }
})(typeof window !== 'undefined' ? window : this);

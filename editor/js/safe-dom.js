/**
 * Safe text and DOM helpers for the editor.
 *
 * With a parser library open, names and text the editor shows come from the
 * library's files (a schema.yang, file and sample names, outputs), so none
 * of it may be read as HTML. Lists are built with DOM APIs (textContent,
 * addEventListener), never with innerHTML and inline handlers; escapeHtml
 * is for the few places that still build an HTML string.
 *
 * Loaded as a plain script in the editor (window.SafeDOM) and as a CommonJS
 * module by editor/test/safe-dom.test.js.
 */
(function (root) {
    'use strict';

    const HTML_ESCAPES = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };

    /** escapeHtml escapes text for an HTML text node or a quoted attribute. */
    function escapeHtml(text) {
        return String(text === undefined || text === null ? '' : text).replace(/[&<>"']/g, c => HTML_ESCAPES[c]);
    }

    /**
     * stripYANGComments replaces YANG's comments ("//" to the end of the
     * line, and "/* ... *\/") with spaces, keeping newlines and leaving
     * quoted strings (where "//" is text) as they are.
     */
    function stripYANGComments(content) {
        const s = String(content);
        let out = '';
        let i = 0;
        while (i < s.length) {
            const c = s[i];
            if (c === '"' || c === "'") {
                // A double-quoted string has backslash escapes; a single-quoted one none.
                let j = i + 1;
                while (j < s.length && s[j] !== c) {
                    j += c === '"' && s[j] === '\\' ? 2 : 1;
                }
                out += s.slice(i, j + 1);
                i = j + 1;
            } else if (c === '/' && s[i + 1] === '/') {
                while (i < s.length && s[i] !== '\n') {
                    i++;
                }
            } else if (c === '/' && s[i + 1] === '*') {
                const end = s.indexOf('*/', i + 2);
                const stop = end < 0 ? s.length : end + 2;
                out += s.slice(i, stop).replace(/[^\n]/g, ' ');
                i = stop;
            } else {
                out += c;
                i++;
            }
        }
        return out;
    }

    /** A YANG identifier (RFC 7950 section 6.2). */
    const YANG_IDENTIFIER = /^[A-Za-z_][A-Za-z0-9_.-]*$/;

    /**
     * extractYANGModuleName returns the name in a YANG text's module (or
     * submodule) statement, ignoring comments. Only a YANG identifier is a
     * name; anything else gives fallback.
     */
    function extractYANGModuleName(content, fallback) {
        const m = stripYANGComments(content).match(/^\s*(?:sub)?module\s+(?:"([^"]*)"|'([^']*)'|([^\s{;]+))\s*\{/m);
        const name = m ? (m[1] !== undefined ? m[1] : m[2] !== undefined ? m[2] : m[3]) : null;
        return name !== null && YANG_IDENTIFIER.test(name) ? name : fallback;
    }

    /**
     * renderRemovableList fills container with one row per item ({name,
     * detail}): the name and detail as text, and a Remove button that calls
     * onRemove(name); with onView, first a View button that calls
     * onView(name). With no items it shows emptyText.
     */
    function renderRemovableList(container, items, onRemove, emptyText, onView) {
        const doc = container.ownerDocument;
        const div = (cls, text) => {
            const d = doc.createElement('div');
            if (cls) {
                d.className = cls;
            }
            if (text !== undefined) {
                d.textContent = text;
            }
            return d;
        };
        if (items.length === 0) {
            container.replaceChildren(div('removable-empty', emptyText));
            return;
        }
        const rows = items.map(item => {
            const row = div('removable-item');
            const head = div('removable-item-header');
            const strong = doc.createElement('strong');
            strong.className = 'removable-item-name';
            strong.textContent = item.name;
            head.append(strong, div('removable-item-detail', item.detail));
            row.append(head);
            if (onView) {
                const view = doc.createElement('button');
                view.className = 'button-secondary removable-item-view';
                view.type = 'button';
                view.textContent = 'View';
                view.addEventListener('click', () => onView(item.name));
                row.append(view);
            }
            const button = doc.createElement('button');
            button.className = 'button-secondary removable-item-remove';
            button.type = 'button';
            button.textContent = 'Remove';
            button.addEventListener('click', () => onRemove(item.name));
            row.append(button);
            return row;
        });
        container.replaceChildren(...rows);
    }

    const api = { escapeHtml, stripYANGComments, extractYANGModuleName, renderRemovableList };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.SafeDOM = api;
    }
})(typeof window !== 'undefined' ? window : this);

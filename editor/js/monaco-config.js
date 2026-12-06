/**
 * Monaco Editor Configuration for GoTTP Editor
 * Sets up Monaco Editor instances and TTP syntax highlighting
 */

let inputEditor = null;
let templateEditor = null;
let outputEditor = null;

// ResultPath helpers (splitResultPath, joinResultPath, locateResultPath, ...)
// come from js/result-path.js, loaded before this file. A ResultPath escapes
// a ".", "*", "[" or "\" inside a key with "\" (interfaces.Gi0/0\.10,
// ports.Gi\[1]), and "" is the root of the results. Text from the results
// shown in a hover goes through escapeMarkdown.

// decorationZ is the zIndex a source-map control's decorations are drawn
// at (HighlightColors.DECORATION_Z): group band < match < variable < hover.
function decorationZ(key) {
    return typeof HighlightColors !== 'undefined' ? HighlightColors.DECORATION_Z[key] : 0;
}

function escapeRegExp(s) {
    return String(s).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

// jsonKeyRegExp matches key as a JSON object key ("key":) in output text.
function jsonKeyRegExp(key) {
    return new RegExp(escapeRegExp(JSON.stringify(String(key))) + '\\s*:');
}

// decodeJSONKey decodes the text between a JSON key's quotes.
function decodeJSONKey(raw) {
    try {
        return JSON.parse('"' + raw + '"');
    } catch (e) {
        return raw;
    }
}

// matchResultPath (a source-map match's ResultPath) is in result-path.js.

// TTP Language Definition - Simplified to avoid infinite recursion
const ttpLanguageDefinition = {
    id: 'ttp',
    extensions: ['.ttp', '.txt'],
    aliases: ['TTP', 'Template Text Parser'],
    mimetypes: ['text/ttp'],
    
    tokenizer: {
        root: [
            // Complete comments only
            [/<!--[\s\S]*?-->/, 'comment'],
            
            // Complete variable syntax only
            [/{{[^}]*}}/, 'variable'],
            
            // Every complete tag, paired or self-closing, any name
            // (<group …>, </doc>, <extend …/>, #615). A tag left open at the
            // end of the line is text until it's closed.
            [/<\/?[A-Za-z_][\w.:-]*(?:\s[^<>]*)?\/?>/, 'keyword'],

            // Everything else (including incomplete tags like just "<")
            [/./, 'text']
        ]
    }
};

// TTP Auto-completion
const ttpCompletionProvider = {
    provideCompletionItems: (model, position) => {
        const suggestions = [
            // Template tags
            {
                label: 'template',
                kind: monaco.languages.CompletionItemKind.Keyword,
                insertText: '<template name="${1:template_name}">\n\t$0\n</template>',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Template container tag'
            },
            {
                label: 'group',
                kind: monaco.languages.CompletionItemKind.Keyword,
                insertText: '<group name="${1:group_name}">\n\t$0\n</group>',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Group pattern matching tag'
            },
            {
                label: 'input',
                kind: monaco.languages.CompletionItemKind.Keyword,
                insertText: '<input load="text">\n\t$0\n</input>',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Input data source configuration'
            },
            {
                label: 'vars',
                kind: monaco.languages.CompletionItemKind.Keyword,
                insertText: '<vars>\n\t$0\n</vars>',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Template variables'
            },
            {
                label: 'lookup',
                kind: monaco.languages.CompletionItemKind.Keyword,
                insertText: '<lookup name="${1:lookup_name}" load="yaml">\n\t$0\n</lookup>',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Lookup table definition'
            },
            
            // Variable syntax
            {
                label: 'variable',
                kind: monaco.languages.CompletionItemKind.Variable,
                insertText: '{{ ${1:variable_name} }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Template variable'
            },
            
            // Common functions
            {
                label: 'to_int',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | to_int }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Convert to integer'
            },
            {
                label: 'to_float',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | to_float }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Convert to float'
            },
            {
                label: 'upper',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | upper }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Convert to uppercase'
            },
            {
                label: 'lower',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | lower }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Convert to lowercase'
            },
            {
                label: 'strip',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | strip }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Strip whitespace'
            },
            {
                label: 'split',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | split("${2:delimiter}") }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Split string by delimiter'
            },
            {
                label: 're',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | re("${2:pattern}") }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Regular expression matching'
            },
            {
                label: 'lookup',
                kind: monaco.languages.CompletionItemKind.Function,
                insertText: '{{ ${1:value} | lookup("${2:table_name}", "${3:key}") }}',
                insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
                documentation: 'Lookup value in lookup table'
            }
        ];
        
        return { suggestions };
    }
};

// TTP folding, symbols and editing rules (#615). The scan is
// js/ttp-folding.js (TtpFolding), loaded before this file.

// ttpLanguageConfiguration: Cmd-/ comments a line out as <!-- -->, and
// {{ }}, quotes and <!-- --> close themselves. There are no indentation
// rules: leading whitespace on a template line is part of what it matches.
const ttpLanguageConfiguration = {
    comments: { blockComment: ['<!--', '-->'] },
    brackets: [['{{', '}}'], ['<!--', '-->']],
    autoClosingPairs: [
        { open: '{{', close: '}}' },
        { open: '"', close: '"' },
        { open: "'", close: "'" },
        { open: '<!--', close: '-->', notIn: ['comment'] },
    ],
    surroundingPairs: [
        { open: '"', close: '"' },
        { open: "'", close: "'" },
    ],
};

// registerTtpLanguageFeatures registers the ttp language's configuration,
// tag folding and group symbols (Cmd-Shift-O, the outline, sticky scroll).
function registerTtpLanguageFeatures() {
    monaco.languages.setLanguageConfiguration('ttp', ttpLanguageConfiguration);
    const kinds = {
        comment: monaco.languages.FoldingRangeKind.Comment,
        region: monaco.languages.FoldingRangeKind.Region,
    };
    monaco.languages.registerFoldingRangeProvider('ttp', {
        provideFoldingRanges: (model) => TtpFolding.foldingRanges(model.getValue()).map(f => (
            f.kind ? { start: f.start, end: f.end, kind: kinds[f.kind] } : { start: f.start, end: f.end }
        )),
    });
    const toSymbol = (g) => ({
        name: g.name,
        detail: g.path,
        kind: monaco.languages.SymbolKind.Struct,
        tags: [],
        range: g.range,
        selectionRange: g.selectionRange,
        children: g.children.map(toSymbol),
    });
    monaco.languages.registerDocumentSymbolProvider('ttp', {
        displayName: 'TTP groups',
        provideDocumentSymbols: (model) => TtpFolding.groupSymbols(model.getValue()).map(toSymbol),
    });
}

// addTtpEnterBetweenTags: Enter between an opening tag and its closing tag
// (<group name="x">|</group>) puts the cursor on a new line between them,
// at the opening line's indentation. An onEnterRules IndentOutdent entry
// can't do this without indenting the new line one level (Monaco 0.45's
// getEnterAction always appends a tab for it), and an indented sample line
// matches differently, so it's a command behind a context key instead.
function addTtpEnterBetweenTags(editor) {
    const between = editor.createContextKey('ttpEnterBetweenTags', false);
    const at = () => {
        const model = editor.getModel();
        const sel = editor.getSelection();
        if (!model || !sel || !sel.isEmpty() || editor.getSelections().length !== 1) return null;
        const text = model.getLineContent(sel.startLineNumber);
        const hit = TtpFolding.enterBetweenTags(text.slice(0, sel.startColumn - 1), text.slice(sel.startColumn - 1));
        return hit ? { sel, hit } : null;
    };
    const update = () => between.set(!!at());
    editor.onDidChangeCursorSelection(update);
    editor.onDidChangeModelContent(update);
    editor.addCommand(monaco.KeyCode.Enter, () => {
        const cur = at();
        if (!cur) {
            editor.trigger('keyboard', 'type', { text: '\n' });
            return;
        }
        const { sel, hit } = cur;
        const line = sel.startLineNumber;
        const col = sel.startColumn;
        editor.pushUndoStop();
        editor.executeEdits('ttp-enter', [{
            range: new monaco.Range(line, col, line, col + hit.removeAfter),
            text: '\n' + hit.indent + '\n' + hit.indent,
        }], [new monaco.Selection(line + 1, hit.indent.length + 1, line + 1, hit.indent.length + 1)]);
        editor.pushUndoStop();
    }, 'ttpEnterBetweenTags && editorTextFocus && !editorReadonly && !suggestWidgetVisible && !inSnippetMode');
}

/**
 * Get word wrap setting from localStorage
 * @param {string} editorName - Name of the editor ('input', 'template', 'output')
 * @returns {string} - 'on' or 'off'
 */
function getWordWrapSetting(editorName) {
    const stored = localStorage.getItem(`wordWrap_${editorName}`);
    // Default to 'on' if not set
    return stored === 'off' ? 'off' : 'on';
}

/**
 * Initialize Monaco Editor
 */
async function initMonacoEditor() {
    // Configure Monaco loader
    require.config({ paths: { vs: 'https://cdn.jsdelivr.net/npm/monaco-editor@0.45.0/min/vs' } });
    
    return new Promise((resolve) => {
        require(['vs/editor/editor.main'], () => {
            // Register TTP language
            monaco.languages.register({ id: 'ttp' });
            monaco.languages.setMonarchTokensProvider('ttp', ttpLanguageDefinition);
            monaco.languages.registerCompletionItemProvider('ttp', ttpCompletionProvider);
            registerTtpLanguageFeatures();

            // The light and dark themes (js/theme.js); the editors start in
            // the one the page was marked with, app.js switches them.
            EditorTheme.defineMonacoThemes(monaco);
            const monacoTheme = EditorTheme.monacoThemeName(document.documentElement.dataset.theme);
            
            // Get word wrap settings from localStorage
            const inputWordWrap = getWordWrapSetting('input');
            const templateWordWrap = getWordWrapSetting('template');
            const outputWordWrap = getWordWrapSetting('output');
            
            // Initialize checkboxes with stored values
            document.getElementById('input-word-wrap').checked = inputWordWrap === 'on';
            document.getElementById('template-word-wrap').checked = templateWordWrap === 'on';
            document.getElementById('output-word-wrap').checked = outputWordWrap === 'on';
            
            // Create input editor
            inputEditor = monaco.editor.create(document.getElementById('input-editor'), {
                value: '',
                language: 'plaintext',
                theme: monacoTheme,
                fontSize: 13,
                fontFamily: 'Consolas, Monaco, "Courier New", monospace',
                minimap: { enabled: false },
                scrollBeyondLastLine: false,
                wordWrap: inputWordWrap,
                automaticLayout: true,
                glyphMargin: true, // Enable glyph margin for gutter markers
                lineNumbers: 'on',
                lineDecorationsWidth: 10,
                overviewRulerLanes: 3 // Enable overview ruler for markers
            });
            
            // Create template editor
            templateEditor = monaco.editor.create(document.getElementById('template-editor'), {
                value: '',
                language: 'ttp',
                theme: monacoTheme,
                fontSize: 13,
                fontFamily: 'Consolas, Monaco, "Courier New", monospace',
                minimap: { enabled: false },
                scrollBeyondLastLine: false,
                wordWrap: templateWordWrap,
                automaticLayout: true,
                // Fold by TTP tags (ttpFoldingProvider), not indentation;
                // the fold controls show on hover (Monaco's default).
                foldingStrategy: 'auto',
                // Pins the enclosing <group name=…> line while scrolling.
                stickyScroll: { enabled: true }
            });
            addTtpEnterBetweenTags(templateEditor);
            
            // Set up error markers listener (global event, not editor method)
            monaco.editor.onDidChangeMarkers((uris) => {
                const model = templateEditor.getModel();
                if (model && uris.includes(model.uri)) {
                    const markers = monaco.editor.getModelMarkers({ resource: model.uri });
                    // Errors will be handled by app.js
                }
            });
            
            // Create output editor (read-only, for displaying results)
            const outputContainer = document.getElementById('output-display');
            // Clear initial message if present
            const initialMsg = outputContainer.querySelector('div');
            if (initialMsg && initialMsg.textContent.includes('Results will appear')) {
                outputContainer.removeChild(initialMsg);
            }
            outputEditor = monaco.editor.create(outputContainer, {
                value: 'Results will appear here after processing...',
                language: 'json',
                theme: monacoTheme,
                fontSize: 13,
                fontFamily: 'Consolas, Monaco, "Courier New", monospace',
                minimap: { enabled: false },
                scrollBeyondLastLine: false,
                wordWrap: outputWordWrap,
                automaticLayout: true,
                readOnly: true,
                folding: true,
                lineNumbers: 'on',
                renderWhitespace: 'selection',
                formatOnPaste: false,
                formatOnType: false,
                cursorStyle: 'line',
                mouseStyle: 'text',
                // Output is read-only, and Monaco draws no markers in a
                // read-only editor unless asked: the Problems markers.
                renderValidationDecorations: 'on'
            });

            // Monaco scrolls its text itself; a native scroll of its
            // layers would leave the text under the line numbers (#573).
            // The container, not getDomNode(): Monaco makes a new
            // .monaco-editor node on every setModel (the input tabs).
            EditorLayout.pinNativeScroll(inputEditor.getContainerDomNode());
            EditorLayout.pinNativeScroll(templateEditor.getContainerDomNode());
            EditorLayout.pinNativeScroll(outputEditor.getContainerDomNode());

            // The Output markers' hover link to the input line (app.js
            // renderOutputMarkers). Without registerCommand the hover says
            // the same without a link, and Problems still jumps.
            if (typeof monaco.editor.registerCommand === 'function') {
                monaco.editor.registerCommand('gottp.revealInput', (_accessor, name, line, column) => {
                    if (typeof app !== 'undefined' && app) {
                        app.revealInput(name, line, column);
                    }
                });
            }
            
            // Add hover handler for result-to-input navigation
            let hoverTimeout = null;
            // Use global variables for navigation decorations (declared at module level)
            
            outputEditor.onMouseMove((e) => {
                // Only handle if source maps are enabled. The shown input
                // may have no matches when the hovered value is another's.
                if (!sourceMapNavigationData.sourceMap) {
                    return;
                }
                
                if (hoverTimeout) {
                    clearTimeout(hoverTimeout);
                }
                
                // Clear previous hover decorations from input editor
                if (currentInputHoverDecorations.length > 0 && inputEditor) {
                    inputEditor.deltaDecorations(currentInputHoverDecorations, []);
                    currentInputHoverDecorations.length = 0; // Clear array
                }
                
                // Clear previous output decorations
                if (currentOutputHoverDecorations.length > 0) {
                    outputEditor.deltaDecorations(currentOutputHoverDecorations, []);
                    currentOutputHoverDecorations.length = 0; // Clear array
                }
                
                if (e.target && e.target.position) {
                    hoverTimeout = setTimeout(() => {
                        const model = outputEditor.getModel();
                        if (!model) return;
                        
                        const position = e.target.position;
                        // A value (not a bracket or blank) may be another
                        // input's: show its tab.
                        if (EditorInputs.onOutputValue(model.getLineContent(position.lineNumber), position.column)) {
                            followOutputToInput(position);
                        }
                        if (!hasNavigationData()) {
                            return;
                        }
                        
                        // Try to find this word as a result path
                        const resultPath = findResultPathAtPosition(model, position);
                        if (resultPath) {
                            // Highlight the key in output editor
                            const line = model.getLineContent(position.lineNumber);
                            const pathSegs = parseResultPath(resultPath);
                            const lastKey = pathSegs.length > 0 ? pathSegs[pathSegs.length - 1].key : '';
                            // The key, quotes included, as its group-name
                            // decoration (source-map-clickable-key).
                            const keyColumns = jsonKeyColumns(line, lastKey);
                            if (keyColumns) {
                                // Clear and set output hover decorations
                                currentOutputHoverDecorations.length = 0;
                                const outputHoverDecs = outputEditor.deltaDecorations([], [{
                                    range: new monaco.Range(position.lineNumber, keyColumns.startColumn, position.lineNumber, keyColumns.endColumn),
                                    options: {
                                        className: 'source-map-hover-highlight',
                                        zIndex: decorationZ('hoverHighlight'),
                                        hoverMessage: { value: `Click to navigate to input (Group: ${escapeMarkdown(resultPath)})` }
                                    }
                                }]);
                                currentOutputHoverDecorations.push(...outputHoverDecs);
                            }
                            
                            // Navigate to input (pass position for better match selection)
                            const decorations = navigateResultToInput(resultPath, position);
                            if (decorations && decorations.length > 0) {
                                // Clear and set input hover decorations
                                currentInputHoverDecorations.length = 0;
                                currentInputHoverDecorations.push(...decorations);
                                
                                // Clear decorations after delay
                                setTimeout(() => {
                                    if (currentInputHoverDecorations.length > 0 && inputEditor) {
                                        inputEditor.deltaDecorations(currentInputHoverDecorations, []);
                                        currentInputHoverDecorations.length = 0; // Clear array
                                    }
                                    if (currentOutputHoverDecorations.length > 0) {
                                        outputEditor.deltaDecorations(currentOutputHoverDecorations, []);
                                        currentOutputHoverDecorations.length = 0; // Clear array
                                    }
                                }, 2000);
                            }
                        }
                    }, 300); // Delay to avoid flickering
                }
            });
            
            // Add click handler for result-to-input navigation
            outputEditor.onMouseDown((e) => {
                // Only handle if source maps are enabled
                if (!sourceMapNavigationData.sourceMap) {
                    return;
                }
                
                if (e.target && e.target.position) {
                    const model = outputEditor.getModel();
                    if (!model) return;
                    
                    const position = e.target.position;
                    // The value may be another input's: show its tab.
                    followOutputToInput(position);
                    if (!hasNavigationData()) {
                        return;
                    }
                    const resultPath = findResultPathAtPosition(model, position);
                    
                    if (resultPath) {
                        // Clear any existing hover decorations
                        if (currentInputHoverDecorations.length > 0 && inputEditor) {
                            inputEditor.deltaDecorations(currentInputHoverDecorations, []);
                            currentInputHoverDecorations.length = 0; // Clear array
                        }
                        if (currentOutputHoverDecorations.length > 0) {
                            outputEditor.deltaDecorations(currentOutputHoverDecorations, []);
                            currentOutputHoverDecorations.length = 0; // Clear array
                        }
                        
                        // Clear previous click decorations before creating new ones
                        if (currentInputClickDecorations.length > 0 && inputEditor) {
                            inputEditor.deltaDecorations(currentInputClickDecorations, []);
                            currentInputClickDecorations.length = 0; // Clear array
                        }
                        
                        // Pass the output position to help select the right match
                        const clickDecorations = navigateResultToInput(resultPath, position);
                        if (clickDecorations && clickDecorations.length > 0) {
                            // Clear and set click decorations
                            currentInputClickDecorations.length = 0;
                            currentInputClickDecorations.push(...clickDecorations);
                        }
                    }
                }
            });
            
            // Add click handler for input-to-result navigation
            inputEditor.onMouseDown((e) => {
                // Only handle if source maps are enabled and we have navigation data
                if (!sourceMapNavigationData.sourceMap || !sourceMapNavigationData.resultPathToMatches || Object.keys(sourceMapNavigationData.resultPathToMatches).length === 0) {
                    return;
                }
                
                if (e.target && e.target.position) {
                    const model = inputEditor.getModel();
                    if (!model) return;
                    
                    const position = e.target.position;
                    
                    // Find which match this position corresponds to
                    const inputSourceMap = sourceMapNavigationData.sourceMap?.Inputs?.[sourceMapNavigationData.inputName];
                    if (!inputSourceMap || !inputSourceMap.Lines) {
                        return;
                    }
                    
                    const lineIndex = position.lineNumber - 1;
                    if (lineIndex >= 0 && lineIndex < inputSourceMap.Lines.length) {
                        const lineMapping = inputSourceMap.Lines[lineIndex];
                        if (lineMapping.Matches && lineMapping.Matches.length > 0) {
                            // Find the match that contains this column position
                            const column = position.column - 1; // Convert to 0-indexed
                            for (let matchIdx = 0; matchIdx < lineMapping.Matches.length; matchIdx++) {
                                const match = lineMapping.Matches[matchIdx];
                                if (column >= match.StartCol && column < match.EndCol) {
                                    // First, check if the click is on a variable within this match
                                    let clickedVariable = null;
                                    if (match.Variables) {
                                        for (const [varName, varRange] of Object.entries(match.Variables)) {
                                            // Check if column is within variable range
                                            // Variables use 0-indexed columns (StartCol inclusive, EndCol exclusive)
                                            if (column >= varRange.StartCol && column < varRange.EndCol) {
                                                clickedVariable = varName;
                                                break;
                                            }
                                        }
                                    }
                                    
                                    const resultPath = normalizeResultPath(matchResultPath(match));
                                    // The child template whose results hold
                                    // the match, for a template with child
                                    // templates (#301).
                                    // With several inputs and no child
                                    // templates, the output has one item
                                    // per input: this input's.
                                    const tpl = templateIndexOf(match, sourceMapNavigationData.templateNames) ?? inputItemInOutput();
                                    {
                                        // Find the match order for this specific match
                                        // We need to find the match that corresponds to this exact input position
                                        const matches = sourceMapNavigationData.resultPathToMatches[resultPath];
                                        let matchOrder = null;
                                        if (matches) {
                                            // Find which match in the array corresponds to this input line/match
                                            // Match by line number and start column to get the exact match
                                            for (let i = 0; i < matches.length; i++) {
                                                if (matches[i].lineNumber === lineIndex + 1 && 
                                                    matches[i].startCol === match.StartCol &&
                                                    matches[i].templateIndex === tpl) {
                                                    matchOrder = matches[i].matchOrder;
                                                    break;
                                                }
                                            }
                                        }
                                        
                                        // If we clicked on a variable, navigate to that specific property
                                        if (clickedVariable) {
                                            // Construct path to the variable: resultPath.variableName
                                            // For array paths, we need to navigate to the specific array item first
                                            const variablePath = childResultPath(resultPath, clickedVariable);
                                            navigateToResultPath(variablePath, matchOrder, tpl);
                                        } else {
                                            // Navigate to the object/array itself
                                            navigateToResultPath(resultPath, matchOrder, tpl);
                                        }
                                    }
                                    break;
                                }
                            }
                        }
                    }
                }
            });
            
            resolve();
        });
    });
}

/**
 * Get input editor instance
 */
function getInputEditor() {
    return inputEditor;
}

/**
 * Get template editor instance
 */
function getTemplateEditor() {
    return templateEditor;
}

/**
 * Get output editor instance
 */
function getOutputEditor() {
    return outputEditor;
}

/**
 * Set error markers in template editor
 */
function setTemplateErrors(errors) {
    if (!templateEditor) return;
    
    const model = templateEditor.getModel();
    const markers = errors.map(error => ({
        severity: monaco.MarkerSeverity.Error,
        startLineNumber: error.line || 1,
        startColumn: error.column || 1,
        endLineNumber: error.line || 1,
        endColumn: error.column || 999,
        message: error.message || 'Error'
    }));
    
    monaco.editor.setModelMarkers(model, 'ttp', markers);
}

/**
 * Clear error markers in template editor
 */
function clearTemplateErrors() {
    if (!templateEditor) return;
    
    const model = templateEditor.getModel();
    monaco.editor.setModelMarkers(model, 'ttp', []);
}

// Global state for source map navigation
let sourceMapNavigationData = {
    sourceMap: null,
    resultPathToMatches: {}, // result path -> array of match info
    matchToResultPath: {}, // match key -> result path
    groupNameToResultPath: {}, // group name -> result path (for fallback)
    lineToMatchOrder: null, // Map from line index to match order for array indexing
    // For a template with child <template>s, the children's names in result
    // order (CompiledTemplate.TemplateNames); null otherwise.
    templateNames: null,
    // The input the data is of (the shown input tab), and its item in the
    // output's outer array when several inputs were parsed (else null).
    inputName: 'Default_Input',
    inputOrdinal: null
};

// Global state for navigation decorations (exposed to window for cleanup)
let currentInputClickDecorations = [];
let currentInputHoverDecorations = [];
let currentOutputHoverDecorations = [];

// Expose to window for cleanup from app.js
if (typeof window !== 'undefined') {
    window.currentInputClickDecorations = currentInputClickDecorations;
    window.currentInputHoverDecorations = currentInputHoverDecorations;
    window.currentOutputHoverDecorations = currentOutputHoverDecorations;
}

/**
 * Build navigation data structure from source map
 * @param {Object} sourceMap - Source map data
 * @param {string} inputName - Input name
 */
function buildSourceMapNavigationData(sourceMap, inputName = 'Default_Input', inputOrdinal = null) {
    sourceMapNavigationData.sourceMap = sourceMap;
    sourceMapNavigationData.inputName = inputName;
    sourceMapNavigationData.inputOrdinal = Number.isInteger(inputOrdinal) ? inputOrdinal : null;
    sourceMapNavigationData.resultPathToMatches = {};
    sourceMapNavigationData.matchToResultPath = {};
    sourceMapNavigationData.groupNameToResultPath = {};
    sourceMapNavigationData.lineToMatchOrder = null;
    sourceMapNavigationData.templateNames = sourceMap && Array.isArray(sourceMap.TemplateNames) ? sourceMap.TemplateNames : null;
    
    if (!sourceMap || !sourceMap.Inputs || !sourceMap.Inputs[inputName]) {
        return;
    }
    
    const inputSourceMap = sourceMap.Inputs[inputName];
    if (!inputSourceMap || !inputSourceMap.Lines) {
        return;
    }
    
    // Debug: count matches by group name and show details
    const groupMatchCounts = {};
    const groupMatchDetails = {};
    const allGroupNames = new Set();
    inputSourceMap.Lines.forEach((lineMapping, lineIndex) => {
        if (lineMapping.Matches && lineMapping.Matches.length > 0) {
            lineMapping.Matches.forEach((match) => {
                const groupName = match.GroupName || '';
                const resultPath = match.ResultPath || '';
                // Log each match to see what we're getting
                if (lineIndex < 10) {
                }
                allGroupNames.add(groupName);
                groupMatchCounts[groupName] = (groupMatchCounts[groupName] || 0) + 1;
                if (!groupMatchDetails[groupName]) {
                    groupMatchDetails[groupName] = [];
                }
                groupMatchDetails[groupName].push({
                    line: lineIndex,
                    resultPath: resultPath,
                    patternIndex: match.PatternIndex || -1,
                    startCol: match.StartCol || 0,
                    endCol: match.EndCol || 0
                });
            });
        }
    });
    
    // Also log all matches to see what we have
    let totalMatches = 0;
    let linesWithMatches = 0;
    inputSourceMap.Lines.forEach((lineMapping, lineIndex) => {
        if (lineMapping.Matches && lineMapping.Matches.length > 0) {
            totalMatches += lineMapping.Matches.length;
            linesWithMatches++;
        }
    });
    
    // Build mapping from result paths to input positions
    // Track match order per result path to map to specific array items
    // We use sequential ordering: each match for a result path gets an incrementing matchOrder
    // Matches on the same line with the same pattern index are considered the same object
    const matchOrderPerPath = {}; // resultPath -> counter
    const lastMatchInfoPerPath = {}; // resultPath -> {lineIndex, patternIndex} for tracking object boundaries
    
    // Process matches in order (by line, then by match index) to assign matchOrder
    inputSourceMap.Lines.forEach((lineMapping, lineIndex) => {
        if (lineMapping.Matches && lineMapping.Matches.length > 0) {
            lineMapping.Matches.forEach((match, matchIndex) => {
                const resultPath = normalizeResultPath(matchResultPath(match));
                const isRoot = resultPath === '' && typeof match.ResultPath === 'string';
                const groupName = match.GroupName || '';
                // Two child templates can give the same path; each counts
                // its own records (#301).
                const templateIndex = templateIndexOf(match, sourceMapNavigationData.templateNames);
                const orderKey = templateIndex === null ? resultPath : templateIndex + '\u0000' + resultPath;
                const matchKey = `${lineIndex}-${matchIndex}`;
                
                // Create a unique match identifier for this specific match
                const matchId = `${lineIndex}-${matchIndex}`;
                
                // Store group name to result path mapping for fallback
                if (groupName && resultPath) {
                    sourceMapNavigationData.groupNameToResultPath[groupName] = resultPath;
                }
                
                // Determine matchOrder: increment when we detect a new object
                // In TTP, when a group matches, it processes patterns in order (0, 1, 2, ...)
                // All matches with increasing pattern indices belong to the same object
                // A new object starts when:
                // 1. This is the first match for this result path, OR
                // 2. The pattern index is <= a previous pattern index (pattern reset = new object), OR
                // 3. There's a significant line gap (more than 1 line = likely new object)
                let matchOrder = null;
                if (resultPath || isRoot) {
                    if (!matchOrderPerPath[orderKey]) {
                        matchOrderPerPath[orderKey] = 0;
                    }
                    
                    const lastMatch = lastMatchInfoPerPath[orderKey];
                    if (!lastMatch) {
                        // First match for this result path
                        matchOrder = matchOrderPerPath[orderKey];
                    } else {
                        // Check if this is a new object
                        const lineGap = lineIndex - lastMatch.lineIndex;
                        const patternReset = match.PatternIndex <= lastMatch.patternIndex;
                        
                        // If pattern reset (went back to earlier pattern) or significant gap, it's a new object
                        if (patternReset || lineGap > 1) {
                            matchOrderPerPath[orderKey]++;
                            matchOrder = matchOrderPerPath[orderKey];
                        } else {
                            // Same object (pattern index increased), use the same matchOrder
                            matchOrder = matchOrderPerPath[orderKey];
                        }
                    }
                    
                    // Update last match info
                    lastMatchInfoPerPath[orderKey] = {
                        lineIndex: lineIndex,
                        patternIndex: match.PatternIndex
                    };
                }
                
                // Create match info with unique identifier
                const matchInfo = {
                    lineNumber: lineIndex + 1,
                    startCol: match.StartCol,
                    endCol: match.EndCol,
                    groupName: match.GroupName,
                    patternIndex: match.PatternIndex,
                    matchId: matchId, // Unique identifier for this match
                    matchOrder: matchOrder, // Order within this result path (for array indexing)
                    templateIndex: templateIndex // the child template's item in the results, or null
                };
                
                if (resultPath || isRoot) {
                    if (!sourceMapNavigationData.resultPathToMatches[resultPath]) {
                        sourceMapNavigationData.resultPathToMatches[resultPath] = [];
                    }
                    sourceMapNavigationData.resultPathToMatches[resultPath].push(matchInfo);
                    
                    // Also map individual variable names to their full path (resultPath.variableName)
                    // This allows clicking on properties in the output to navigate back to the input
                    if (match.Variables) {
                        Object.keys(match.Variables).forEach(varName => {
                            const variablePath = childResultPath(resultPath, varName);
                            if (!sourceMapNavigationData.resultPathToMatches[variablePath]) {
                                sourceMapNavigationData.resultPathToMatches[variablePath] = [];
                            }
                            // Use the same matchInfo so variables point to the same input location
                            sourceMapNavigationData.resultPathToMatches[variablePath].push(matchInfo);
                        });
                    }
                }
                
                // Also map by group name as fallback
                if (groupName && groupName !== resultPath && groupName !== '_') {
                    if (!sourceMapNavigationData.resultPathToMatches[groupName]) {
                        sourceMapNavigationData.resultPathToMatches[groupName] = [];
                    }
                    sourceMapNavigationData.resultPathToMatches[groupName].push(matchInfo);
                }
                
                sourceMapNavigationData.matchToResultPath[matchKey] = resultPath;
            });
        }
    });
}

/**
 * Navigate from input to result (click handler)
 * @param {number} lineNumber - Line number in input
 * @param {number} column - Column number in input
 */
function navigateInputToResult(lineNumber, column) {
    if (!sourceMapNavigationData.sourceMap) {
        return;
    }
    
    const inputName = sourceMapNavigationData.inputName;
    const inputSourceMap = sourceMapNavigationData.sourceMap.Inputs[inputName];
    if (!inputSourceMap || !inputSourceMap.Lines) {
        return;
    }
    
    const lineIndex = lineNumber - 1;
    if (lineIndex < 0 || lineIndex >= inputSourceMap.Lines.length) {
        return;
    }
    
    const lineMapping = inputSourceMap.Lines[lineIndex];
    if (!lineMapping.Matches || lineMapping.Matches.length === 0) {
        return;
    }
    
    // Find the match that contains this column
    let targetMatch = null;
    for (const match of lineMapping.Matches) {
        // Check if column is within match range
        if (column >= match.StartCol + 1 && column <= match.EndCol + 1) {
            targetMatch = match;
            break;
        }
    }
    
    // If no specific match found, use the first match on the line
    if (!targetMatch && lineMapping.Matches.length > 0) {
        targetMatch = lineMapping.Matches[0];
    }
    
    if (targetMatch) {
        navigateToResultPath(matchResultPath(targetMatch), null, templateIndexOf(targetMatch, sourceMapNavigationData.templateNames) ?? inputItemInOutput());
    }
}

/**
 * The shown input's item in the output's outer array, when several inputs
 * were parsed and the output (JSON) has one item per input; else null.
 */
function inputItemInOutput() {
    const i = sourceMapNavigationData.inputOrdinal;
    if (i === null || sourceMapNavigationData.templateNames) {
        return null;
    }
    const order = typeof app !== 'undefined' && app && app.problemSources ? app.problemSources.inputOrder : null;
    const model = getOutputEditor()?.getModel();
    if (!Array.isArray(order) || !model) {
        return null;
    }
    return scanJSONIndex(model.getValue()).itemStarts.length === order.length ? i : null;
}

/**
 * followOutputToInput shows the input tab whose result holds an output
 * position (several inputs, no child templates: one output item per input
 * in the engine's order). It returns true when the tab changed.
 */
function followOutputToInput(position) {
    // The scratch pad's input tabs, or a multi-input parser's captures.
    if (typeof app === 'undefined' || !app || !app.inputTabs || (app.inputTabs.isSampleMode() && !app.inputTabs.isCaptureMode())) {
        return false;
    }
    const order = app.problemSources ? app.problemSources.inputOrder : null;
    const sm = sourceMapNavigationData.sourceMap;
    const model = getOutputEditor()?.getModel();
    if (!Array.isArray(order) || order.length < 2 || !sm || !model) {
        return false;
    }
    const text = model.getValue();
    const item = outputTemplateIndexAt(text, position.lineNumber);
    const name = EditorInputs.inputAtOutputItem(order, item, scanJSONIndex(text).itemStarts.length, Array.isArray(sm.TemplateNames));
    if (!name || name === app.inputTabs.activeName() || !app.inputTabs.hasTab(name)) {
        return false;
    }
    app.inputTabs.select(name);
    return true;
}

/** Whether there is navigation data to go from output to input. */
function hasNavigationData() {
    return !!(sourceMapNavigationData.sourceMap && sourceMapNavigationData.resultPathToMatches && Object.keys(sourceMapNavigationData.resultPathToMatches).length > 0);
}

/**
 * Navigate to a result path in the output editor
 * @param {string} resultPath - Path in result structure (e.g., "interfaces[0]")
 * @param {number|null} matchOrder - which item of an array path to go to
 * @param {number|null} tpl - for a template with child templates, the
 *     child's item in the results to look in (#301)
 */
function navigateToResultPath(resultPath, matchOrder = null, tpl = null) {
    const outputEditor = getOutputEditor();
    if (!outputEditor || typeof resultPath !== 'string') {
        return;
    }
    
    const model = outputEditor.getModel();
    if (!model) {
        return;
    }
    
    const content = model.getValue();
    const lines = content.split('\n');
    let targetLine = -1;
    let targetColumn = 1;
    
    
    // Exact: find the path's key (or array item) in the JSON output. A
    // variable whose key isn't in the output (a path variable, which forms
    // the record's path) goes to the nearest record above it.
    {
        const segs = parseResultPath(resultPath);
        for (let n = segs.length; n >= 0; n--) {
            const hit = locateResultPath(content, joinResultPath(segs.slice(0, n)), n === segs.length ? matchOrder : null, tpl);
            if (hit && (hit.kind !== 'root' || segs.length === 0)) {
                revealOutputTarget(outputEditor, hit.line, hit.col, hit.kind === 'key' ? hit.endCol : null, resultPath);
                return;
            }
        }
    }
    
    // Otherwise (output that isn't JSON) search the text for the keys.
    // The path's segments, unescaped, formatters (* and **) removed:
    //   "show_system_detail.smms[0]" -> arrayName=smms, index=0, variableName=null
    //   "show_system_detail.smms[0].serial" -> arrayName=smms, index=0, variableName=serial
    //   "interfaces.Gi0/0\.10" -> ["interfaces", "Gi0/0.10"]
    // Only an unescaped "[n]" is an index: the key "Gi[1]" is "Gi\[1]".
    const parsedSegments = parseResultPath(resultPath);
    let arrayName = null;
    let arrayIndex = null;
    let variableName = null;
    let varPathParts = [];
    let arraySegIdx = -1;
    for (let k = parsedSegments.length - 1; k >= 0; k--) {
        if (parsedSegments[k].index !== null) {
            arraySegIdx = k;
            break;
        }
    }
    if (arraySegIdx >= 0) {
        const seg = parsedSegments[arraySegIdx];
        arrayName = seg.key;
        arrayIndex = seg.index;
        varPathParts = parsedSegments.slice(arraySegIdx + 1).map(seg => seg.key);
        variableName = varPathParts.length > 0 ? varPathParts[varPathParts.length - 1] : null;
    }
    
    // Check if the path contains a variable (for non-array paths)
    const hasVariable = parsedSegments.length > 1 && arraySegIdx < 0;
    if (hasVariable) {
        variableName = parsedSegments[parsedSegments.length - 1].key;
    }
    const baseKeys = (hasVariable ? parsedSegments.slice(0, -1) : parsedSegments).map(seg => seg.key);
    
    // Strategy 1: If we have an array path like "smms[0]", find the array and navigate to the nth item
    let arrayKeyLine = -1;
    
    if (arrayName !== null && arrayIndex !== null) {
        // First, find the parent context if the path has multiple parts
        // For "show_system_detail.smms[0]", we need to find "smms" inside "show_system_detail"
        const parentParts = parsedSegments.slice(0, arraySegIdx + 1);
        
        // If there's a parent context, find it first
        let searchStartLine = 0;
        if (parentParts.length > 1) {
            // Find the parent key first (e.g., "show_system_detail")
            const parentKey = parentParts[0].key;
            
            for (let i = 0; i < lines.length; i++) {
                const line = lines[i];
                const parentMatch = line.match(jsonKeyRegExp(parentKey));
                if (parentMatch) {
                    searchStartLine = i;
                    break;
                }
            }
        }
        
        // Now search for the array key starting from the parent context
        for (let i = searchStartLine; i < lines.length; i++) {
            const line = lines[i];
            const jsonKeyMatch = line.match(jsonKeyRegExp(arrayName));
            if (jsonKeyMatch) {
                arrayKeyLine = i + 1;
                
                // Now find the nth array item (the arrayIndex'th item)
                // Look for array start
                let bracketLine = -1;
                for (let j = i; j < lines.length && j < i + 10; j++) {
                    if (lines[j].includes('[')) {
                        bracketLine = j;
                        break;
                    }
                }
                
                if (bracketLine >= 0) {
                    // Count objects in the array until we find the one at arrayIndex
                    let objectCount = 0;
                    let braceDepth = 0;
                    let bracketDepth = 1; // We're inside the array
                    
                    for (let j = bracketLine + 1; j < lines.length; j++) {
                        const scanLine = lines[j];
                        const trimmed = scanLine.trim();
                        
                        // Track bracket depth to know when array ends
                        for (const ch of scanLine) {
                            if (ch === '[') bracketDepth++;
                            if (ch === ']') bracketDepth--;
                        }
                        
                        if (bracketDepth <= 0) {
                            // Array ended
                            break;
                        }
                        
                        // Track brace depth for object counting
                        for (const ch of scanLine) {
                            if (ch === '{') braceDepth++;
                            if (ch === '}') braceDepth--;
                        }
                        
                        // Opening brace at depth 1 = start of an array item
                        if (trimmed.startsWith('{') && braceDepth === 1) {
                            if (objectCount === arrayIndex) {
                                // This is the object we want
                                const objectStartLine = j + 1;
                                
                                // If we have a variableName, find it within this object
                                // Handle nested paths like "io.model" by splitting and navigating through each level
                                if (variableName) {
                                    let searchStartLine = j + 1;
                                    let currentDepth = 1;
                                    let foundFinalVar = false;
                                    
                                    // Determine the expected indent for properties at the current level
                                    const objectLine = lines[j];
                                    const objectIndent = objectLine.match(/^\s*/)?.[0]?.length || 0;
                                    let expectedPropertyIndent = objectIndent + 2; // Properties are 2 spaces inside
                                    
                                    // Navigate through each part of the variable path
                                    for (let partIdx = 0; partIdx < varPathParts.length; partIdx++) {
                                        const currentPart = varPathParts[partIdx];
                                        const isLastPart = partIdx === varPathParts.length - 1;
                                        let foundPart = false;
                                        
                                        let objBraceDepth = currentDepth;
                                        for (let k = searchStartLine; k < lines.length; k++) {
                                            const objLine = lines[k];
                                            const lineIndent = objLine.match(/^\s*/)?.[0]?.length || 0;
                                            
                                            // Look for the key on this line BEFORE counting braces
                                            // For the last part (the actual variable), only match at the expected indent level
                                            // This prevents finding "serial" inside "io" when we want the direct "serial"
                                            const varMatch = objLine.match(jsonKeyRegExp(currentPart));
                                            if (varMatch) {
                                                // For single-part paths (like just "serial"), only match at the property level
                                                // For nested paths (like "io.serial"), allow traversing into nested objects
                                                const isSinglePartPath = varPathParts.length === 1;
                                                const isAtCorrectIndent = lineIndent === expectedPropertyIndent;
                                                
                                                if (isSinglePartPath && !isAtCorrectIndent) {
                                                    // Skip this match - it's inside a nested object
                                                    // Continue searching but update brace depth first
                                                    for (const ch of objLine) {
                                                        if (ch === '{') objBraceDepth++;
                                                        if (ch === '}') objBraceDepth--;
                                                    }
                                                    continue;
                                                }
                                                
                                                if (isLastPart) {
                                                    // This is the final variable - set target
                                                    targetLine = k + 1;
                                                    targetColumn = varMatch.index + 1;
                                                    foundFinalVar = true;
                                                } else {
                                                    // This is an intermediate object - find its opening brace and continue from there
                                                    // Find the opening brace for this object and update expected indent
                                                    for (let m = k; m < lines.length && m < k + 5; m++) {
                                                        if (lines[m].includes('{')) {
                                                            searchStartLine = m + 1;
                                                            currentDepth = 1;
                                                            // Update expected indent for nested object properties
                                                            const nestedObjLine = lines[m];
                                                            const nestedObjIndent = nestedObjLine.match(/^\s*/)?.[0]?.length || 0;
                                                            expectedPropertyIndent = nestedObjIndent + 2;
                                                            break;
                                                        }
                                                    }
                                                }
                                                foundPart = true;
                                                break;
                                            }
                                            
                                            // Track brace depth
                                            for (const ch of objLine) {
                                                if (ch === '{') objBraceDepth++;
                                                if (ch === '}') objBraceDepth--;
                                            }
                                            if (objBraceDepth <= 0) {
                                                // Object ended before finding the key
                                                break;
                                            }
                                        }
                                        
                                        if (!foundPart) {
                                            break;
                                        }
                                        if (foundFinalVar) {
                                            break;
                                        }
                                    }
                                    
                                    if (targetLine < 0) {
                                        targetLine = objectStartLine;
                                        targetColumn = 1;
                                    }
                                } else {
                                    targetLine = objectStartLine;
                                    targetColumn = 1;
                                }
                                break;
                            }
                            objectCount++;
                        }
                    }
                }
                break;
            }
        }
    }
    
    // Strategy 1b: for non-array paths, find each key of the path in turn,
    // each after the one before
    if (arrayKeyLine <= 0 && baseKeys.length > 0) {
        let from = 0;
        let found = null;
        for (const key of baseKeys) {
            found = null;
            for (let i = from; i < lines.length; i++) {
                const jsonKeyMatch = lines[i].match(jsonKeyRegExp(key));
                if (jsonKeyMatch) {
                    found = { line: i, column: jsonKeyMatch.index + 1 };
                    break;
                }
            }
            if (!found) {
                break;
            }
            from = found.line + 1;
        }
        if (found) {
            arrayKeyLine = found.line + 1;
            targetLine = found.line + 1;
            targetColumn = found.column;
        }
    }
    
    // Strategy 2: Split path by dots only (colons might be part of the key name)
    // Handle paths like "cms:show-cable-modem.modem-entry" where the first part has a colon
    if (arrayKeyLine <= 0) {
        const dotParts = baseKeys.filter(p => p.length > 0);
        
        if (dotParts.length > 0) {
            // Try the last part of basePath (most specific, excluding variable)
            const lastPart = dotParts[dotParts.length - 1];
            
            for (let i = 0; i < lines.length; i++) {
                const line = lines[i];
                const jsonKeyMatch = line.match(jsonKeyRegExp(lastPart));
                if (jsonKeyMatch) {
                    arrayKeyLine = i + 1;
                    targetLine = i + 1;
                    targetColumn = jsonKeyMatch.index + 1;
                    break;
                }
            }
        }
    }
    
    // Strategy 3: Try first part (might contain colons)
    if (arrayKeyLine <= 0 && baseKeys.length > 1) {
        const firstPart = baseKeys[0];
        
        for (let i = 0; i < lines.length; i++) {
            const line = lines[i];
            const indentMatch = line.match(/^(\s*)/);
            const indent = indentMatch ? indentMatch[1].length : 0;
            
            // Top-level keys typically have 0-4 spaces of indentation
            if (indent <= 4) {
                const jsonKeyMatch = line.match(jsonKeyRegExp(firstPart));
                if (jsonKeyMatch) {
                    arrayKeyLine = i + 1;
                    targetLine = i + 1;
                    targetColumn = jsonKeyMatch.index + 1;
                    break;
                }
            }
        }
    }
    
    // If we found the array key and have a match order, navigate to the specific array item
    // But skip this if we already found a targetLine using the arrayIndex from the path
    if (arrayKeyLine > 0 && matchOrder !== null && matchOrder !== undefined && targetLine <= 0) {
        // First, count how many objects are actually in the array
        let arrayStartLine = -1;
        let totalObjects = 0;
        const arrayKeyIndent = lines[arrayKeyLine - 1].match(/^(\s*)/)?.[1]?.length || 0;
        let expectedIndent = arrayKeyIndent + 2;
        
        // Find array start
        for (let i = arrayKeyLine - 1; i < lines.length && i < arrayKeyLine + 10; i++) {
            const line = lines[i];
            if (line.includes('[')) {
                arrayStartLine = i + 1;
                // Determine actual indent by looking at first object
                for (let j = arrayStartLine; j < lines.length && j < arrayStartLine + 5; j++) {
                    const checkLine = lines[j];
                    const checkTrimmed = checkLine.trim();
                    if (checkTrimmed.startsWith('{')) {
                        expectedIndent = checkLine.match(/^(\s*)/)?.[1]?.length || 0;
                        break;
                    }
                }
                break;
            }
        }
        
        // Count total objects in array (scan until closing bracket)
        if (arrayStartLine > 0) {
            let braceDepth = 0;
            let inArray = false;
            for (let i = arrayStartLine - 1; i < lines.length; i++) {
                const line = lines[i];
                const trimmed = line.trim();
                const indent = line.match(/^(\s*)/)?.[1]?.length || 0;
                
                if (!inArray && trimmed.includes('[')) {
                    inArray = true;
                    braceDepth = 1;
                    continue;
                }
                
                if (inArray) {
                    // Count opening braces for objects at array level
                    if (trimmed.startsWith('{') && indent === expectedIndent) {
                        totalObjects++;
                    }
                    
                    // Track brace depth
                    for (const char of line) {
                        if (char === '[') braceDepth++;
                        if (char === ']') braceDepth--;
                        if (char === '{') braceDepth++;
                        if (char === '}') braceDepth--;
                    }
                    
                    // End of array
                    if (braceDepth === 0) {
                        break;
                    }
                }
            }
        }
        
        // If matchOrder is out of range or array is empty, don't proceed
        if (totalObjects === 0) {
            // Fallback: just navigate to the array key line
            targetLine = arrayKeyLine;
            targetColumn = 1;
        } else {
            let targetMatchOrder = matchOrder;
            if (matchOrder >= totalObjects) {
                targetMatchOrder = Math.max(0, totalObjects - 1);
            }
            
            // Now find the specific object
            let objectCount = 0;
            let braceDepth = 0;
            let inArray = false;
            
            for (let i = arrayStartLine - 1; i < lines.length; i++) {
                if (i < 0 || i >= lines.length) break;
                const line = lines[i];
                if (!line) break;
                const trimmed = line.trim();
                const indent = line.match(/^(\s*)/)?.[1]?.length || 0;
                
                if (!inArray && trimmed.includes('[')) {
                    inArray = true;
                    braceDepth = 1;
                    continue;
                }
                
                if (inArray) {
                    // Check if this line starts a new object at array level
                    if (trimmed.startsWith('{') && indent === expectedIndent) {
                        if (objectCount === targetMatchOrder) {
                            // Found the target object
                            const objectStartLine = i + 1;
                            
                            // If we have a variable name, find that property within this object
                            if (variableName) {
                                const objectIndent = indent;
                                const propertyIndent = objectIndent + 2; // Properties are indented 2 spaces inside object
                                
                                // Search within this object for the variable property
                                let objectBraceDepth = 1;
                                let foundProperty = false;
                                
                                for (let j = i; j < lines.length && objectBraceDepth > 0; j++) {
                                    const propLine = lines[j];
                                    const propTrimmed = propLine.trim();
                                    const propIndent = propLine.match(/^(\s*)/)?.[1]?.length || 0;
                                    
                                    // Check if this line contains the property we're looking for
                                    if (propIndent === propertyIndent) {
                                        const propMatch = propLine.match(jsonKeyRegExp(variableName));
                                        if (propMatch) {
                                            targetLine = j + 1;
                                            targetColumn = propMatch.index + 1;
                                            foundProperty = true;
                                            break;
                                        }
                                    }
                                    
                                    // Track object brace depth
                                    for (const char of propLine) {
                                        if (char === '{') objectBraceDepth++;
                                        if (char === '}') objectBraceDepth--;
                                    }
                                }
                                
                                if (!foundProperty) {
                                    // Fallback to object start if property not found
                                    targetLine = objectStartLine;
                                    targetColumn = line.indexOf('{') + 1;
                                }
                            } else {
                                // No variable, just navigate to object start
                                targetLine = objectStartLine;
                                targetColumn = line.indexOf('{') + 1;
                            }
                            break;
                        }
                        objectCount++;
                    }
                    
                    // Track brace depth to know when array ends
                    for (const char of line) {
                        if (char === '[') braceDepth++;
                        if (char === ']') braceDepth--;
                        if (char === '{') braceDepth++;
                        if (char === '}') braceDepth--;
                    }
                    
                    if (braceDepth === 0) {
                        // End of array
                        break;
                    }
                }
            }
            
            if (targetLine <= 0) {
                // Fallback to array key line
                targetLine = arrayKeyLine;
                targetColumn = 1;
            }
        }
    }
    
    if (targetLine > 0) {
        let keyEnd = null;
        if (variableName) {
            const propMatch = lines[targetLine - 1].match(jsonKeyRegExp(variableName));
            if (propMatch) {
                targetColumn = propMatch.index + 1;
                keyEnd = propMatch.index + propMatch[0].indexOf('"', 1) + 2;
            }
        }
        revealOutputTarget(outputEditor, targetLine, targetColumn, keyEnd, resultPath);
    }
}

/**
 * Reveal a line of the output editor and highlight it briefly: the key from
 * column to keyEnd (exclusive), or the whole line when keyEnd is null.
 */
function revealOutputTarget(outputEditor, targetLine, targetColumn, keyEnd, resultPath) {
    outputEditor.setPosition({ lineNumber: targetLine, column: targetColumn });
    outputEditor.revealLineInCenter(targetLine);
    const highlightRange = keyEnd !== null
        ? new monaco.Range(targetLine, targetColumn, targetLine, keyEnd)
        : new monaco.Range(targetLine, 1, targetLine, 1000);
    const decorations = outputEditor.deltaDecorations([], [{
        range: highlightRange,
        options: {
            className: 'source-map-hover-highlight',
            zIndex: decorationZ('hoverHighlight'),
            isWholeLine: keyEnd === null,
            hoverMessage: { value: `Result path: ${resultPath === '' ? '(root)' : escapeMarkdown(resultPath)}` }
        }
    }]);
    // Remove highlight after 2 seconds
    setTimeout(() => {
        outputEditor.deltaDecorations(decorations, []);
    }, 2000);
}

/**
 * The index of the item of the output's outermost array that line is in:
 * for a template with child templates, the child template's results. null
 * when the output isn't JSON or the line holds nothing of an item.
 * @param {string} text - the output
 * @param {number} line - 1-based
 * @returns {number|null}
 */
function outputTemplateIndexAt(text, line) {
    const { entries } = scanJSONIndex(text);
    // The last entry at or before the line is in the same item.
    let tpl = null;
    for (const e of entries) {
        if (e.line > line) {
            break;
        }
        tpl = e.tpl;
    }
    return tpl;
}

/**
 * Navigate from result to input (hover/click handler)
 * @param {string} resultPath - Path in result structure
 * @param {Object} outputPosition - Optional output editor position to help select the right match
 */
function navigateResultToInput(resultPath, outputPosition = null) {
    // Compare paths by their segments (unescaped, formatters removed), so
    // an escaped "." in a key (interfaces.Gi0/0\.10) is not a separator.
    const pathSegs = resultPathSegments(resultPath);
    const pathWithoutFormatters = pathSegs.join('.');
    const sameSegs = (a, b) => a.length === b.length && a.every((x, i) => x === b[i]);
    const endsWithSegs = (a, b) => b.length > 0 && a.length > b.length && sameSegs(a.slice(a.length - b.length), b);
    const startsWithSegs = (a, b) => a.length > b.length && sameSegs(a.slice(0, b.length), b);
    const entries = Object.entries(sourceMapNavigationData.resultPathToMatches).map(([key, value]) => [resultPathSegments(key), value]);
    
    // Try exact match first
    let matches = sourceMapNavigationData.resultPathToMatches[pathWithoutFormatters] || 
                  sourceMapNavigationData.resultPathToMatches[resultPath];
    
    // If no exact match, try to find nested paths
    // For nested paths like "parent.nested", try to match the full path or parts
    if (!matches || matches.length === 0) {
        // Exact match (formatters aside), else a path that ends with this
        // path (for nested groups where we only have the nested part)
        for (const [keySegs, value] of entries) {
            if (sameSegs(keySegs, pathSegs) || endsWithSegs(keySegs, pathSegs)) {
                matches = value;
                break;
            }
        }
    }
    
    // If still no match, try to find paths that start with this path
    // e.g., if resultPath is "parent", look for "parent.nested"
    if (!matches || matches.length === 0) {
        for (const [keySegs, value] of entries) {
            if (startsWithSegs(keySegs, pathSegs)) {
                matches = value;
                break;
            }
        }
    }
    
    // If still no match, try group name fallback (last resort)
    // Extract the last part of the path (group name)
    if (!matches || matches.length === 0) {
        if (pathSegs.length > 0) {
            matches = sourceMapNavigationData.resultPathToMatches[pathSegs[pathSegs.length - 1]];
        }
    }
    
    // If still no match, try all keys that contain this path (very last resort)
    if (!matches || matches.length === 0) {
        for (const [keySegs, value] of entries) {
            const keyPath = keySegs.join('.');
            if (pathWithoutFormatters && keyPath && (keyPath.includes(pathWithoutFormatters) || 
                pathWithoutFormatters.includes(keyPath))) {
                matches = value;
                break;
            }
        }
    }
    
    if (!matches || matches.length === 0) {
        return [];
    }
    
    // For a template with child templates, keep the matches of the child
    // whose results hold the output position: two children can give the
    // same path (#301).
    if (outputPosition && sourceMapNavigationData.templateNames) {
        const outputModel = getOutputEditor()?.getModel();
        const tpl = outputModel ? outputTemplateIndexAt(outputModel.getValue(), outputPosition.lineNumber) : null;
        if (tpl !== null) {
            const own = matches.filter(m => m.templateIndex === tpl);
            if (own.length > 0) {
                matches = own;
            }
        }
    }
    
    // If we have multiple matches and an output position, try to find the best match
    // by looking at the output JSON structure to determine which array item we're in
    let match = matches[0];
    if (matches.length > 1 && outputPosition) {
        const outputEditor = getOutputEditor();
        const outputModel = outputEditor?.getModel();
        
        if (outputModel) {
            // Find which array item this output position is in
            const outputLine = outputPosition.lineNumber;
            const outputContent = outputModel.getValue();
            const outputLines = outputContent.split('\n');
            
            // Look backwards from the clicked line to find the array item start
            let arrayItemIndex = -1;
            let arrayStartLine = -1;
            let arrayKeyIndent = -1;
            let expectedIndent = -1;
            
            // Strategy: Find which object contains the clicked line, then count objects from array start
            // First, find the object start by looking backwards for the opening brace
            let objectStartLine = -1;
            let objectIndent = -1;
            
            // Look backwards to find the opening brace of the object containing this line
            // We need to track brace depth to find the object that contains the clicked line
            let braceDepth = 0;
            let bracketDepth = 0;
            
            // First, scan backwards to find where we are in the structure
            for (let i = outputLine - 1; i >= 0 && i >= outputLine - 1000; i--) {
                const line = outputLines[i];
                const trimmed = line.trim();
                const indent = line.match(/^(\s*)/)?.[1]?.length || 0;
                
                // Track depth by counting braces and brackets
                for (let j = line.length - 1; j >= 0; j--) {
                    const char = line[j];
                    if (char === '}') braceDepth++;
                    if (char === '{') braceDepth--;
                    if (char === ']') bracketDepth++;
                    if (char === '[') bracketDepth--;
                }
                
                // If we find an opening brace at the right indent level and we're in an array, this might be our object
                if (trimmed.startsWith('{') && bracketDepth > 0) {
                    // Check if this brace is at array-item level (indent should be consistent)
                    // We want the brace that starts the object containing our clicked line
                    if (braceDepth === 0 && bracketDepth > 0) {
                        objectStartLine = i + 1;
                        objectIndent = indent;
                        break;
                    }
                }
            }
            
            // Alternative: if we didn't find it with depth tracking, look for the nearest opening brace
            if (objectStartLine === -1) {
                // Look backwards for opening brace that's likely an object start
                for (let i = outputLine - 1; i >= 0 && i >= outputLine - 500; i--) {
                    const line = outputLines[i];
                    const trimmed = line.trim();
                    const indent = line.match(/^(\s*)/)?.[1]?.length || 0;
                    
                    // Look for opening brace that's indented (not at start of line, likely an object)
                    if (trimmed.startsWith('{') && indent > 0) {
                        // Check if next few lines look like object properties
                        let looksLikeObject = false;
                        for (let j = i + 1; j < Math.min(i + 5, outputLines.length); j++) {
                            const nextLine = outputLines[j];
                            if (nextLine.includes(':') || nextLine.includes('"')) {
                                looksLikeObject = true;
                                break;
                            }
                        }
                        
                        if (looksLikeObject) {
                            objectStartLine = i + 1;
                            objectIndent = indent;
                            break;
                        }
                    }
                }
            }
            
            // Now find the array key - look for "cms:show-cable-modem" or similar
            // Get the group name from matches to find the right array key
            let arrayKeyName = null;
            if (matches.length > 0 && matches[0].groupName) {
                // Try to find the result path that contains this group
                for (const [key, value] of Object.entries(sourceMapNavigationData.resultPathToMatches)) {
                    if (key.includes('modem-entry') || key.includes('cms')) {
                        const pathParts = parseResultPath(key);
                        arrayKeyName = pathParts.length > 0 ? pathParts[0].key : null; // e.g., "cms:show-cable-modem"
                        break;
                    }
                }
            }
            
            // If we found the object start, now find the array that contains it
            if (objectStartLine > 0 && objectIndent >= 0) {
                // Look backwards from object start to find the array key
                // The array key should be before the object, with less indentation
                for (let i = objectStartLine - 1; i >= 0 && i >= objectStartLine - 100; i--) {
                    const line = outputLines[i];
                    const trimmed = line.trim();
                    const indent = line.match(/^(\s*)/)?.[1]?.length || 0;
                    
                    // Look for array key pattern: "key": [
                    if (trimmed.includes('[') && indent < objectIndent) {
                        // Check if this looks like an array key (has a key name before the bracket)
                        const keyMatch = line.match(/"([^"]+)"\s*:\s*\[/);
                        if (keyMatch) {
                            arrayStartLine = i + 1;
                            arrayKeyIndent = indent;
                            expectedIndent = objectIndent;
                            
                            break;
                        } else if (trimmed.startsWith('[')) {
                            // Just an opening bracket, might be the array start
                            arrayStartLine = i + 1;
                            arrayKeyIndent = indent;
                            expectedIndent = objectIndent;
                            break;
                        }
                    }
                }
            }
            
            // Fallback: search from beginning of file for array key
            if (arrayStartLine === -1) {
                // Try common array key names
                const possibleKeys = ['cms:show-cable-modem', 'modem-entry'];
                
                for (const keyName of possibleKeys) {
                    const escapedKeyName = keyName.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
                    for (let i = 0; i < Math.min(50, outputLines.length); i++) {
                        const line = outputLines[i];
                        const keyMatch = line.match(new RegExp(`"${escapedKeyName}"\\s*:\\s*\\[`));
                        if (keyMatch) {
                            arrayStartLine = i + 1;
                            arrayKeyIndent = line.match(/^(\s*)/)?.[1]?.length || 0;
                            
                            // Determine actual indent by looking at first object
                            for (let j = arrayStartLine; j < outputLines.length && j < arrayStartLine + 10; j++) {
                                const objLine = outputLines[j];
                                const objTrimmed = objLine.trim();
                                if (objTrimmed.startsWith('{')) {
                                    expectedIndent = objLine.match(/^(\s*)/)?.[1]?.length || 0;
                                    break;
                                }
                            }
                            
                            break;
                        }
                    }
                    if (arrayStartLine > 0) break;
                }
            }
            
            // If we still don't have array start but have object start, use object indent to infer array
            if (arrayStartLine === -1 && objectStartLine > 0 && objectIndent >= 0) {
                // Look backwards from object for opening bracket
                for (let i = objectStartLine - 1; i >= 0 && i >= objectStartLine - 200; i--) {
                    const line = outputLines[i];
                    if (line.includes('[')) {
                        arrayStartLine = i + 1;
                        arrayKeyIndent = line.match(/^(\s*)/)?.[1]?.length || 0;
                        expectedIndent = objectIndent;
                        break;
                    }
                }
            }
            
            // Strategy 2: If we didn't find the key, look backwards for opening bracket
            // Track brace depth to find the array we're in
            if (arrayStartLine === -1) {
                let braceDepth = 0;
                let bracketDepth = 0;
                let foundArrayStart = false;
                
                // Look backwards to find the array start
                for (let i = outputLine - 1; i >= 0 && i >= outputLine - 10000; i--) {
                    const line = outputLines[i];
                    const trimmed = line.trim();
                    
                    // Track depth
                    for (const char of line) {
                        if (char === '}') braceDepth++;
                        if (char === '{') braceDepth--;
                        if (char === ']') bracketDepth++;
                        if (char === '[') {
                            bracketDepth--;
                            // If we find an opening bracket and we're at the right depth, this might be our array
                            if (bracketDepth === 0 && braceDepth === 0) {
                                const indent = line.match(/^(\s*)/)?.[1]?.length || 0;
                                if (indent <= 10) { // Reasonable top-level array
                                    arrayStartLine = i + 1;
                                    arrayKeyIndent = indent;
                                    
                                    // Determine actual indent by looking at first object
                                    for (let j = arrayStartLine; j < outputLines.length && j < arrayStartLine + 10; j++) {
                                        const checkLine = outputLines[j];
                                        const checkTrimmed = checkLine.trim();
                                        if (checkTrimmed.startsWith('{')) {
                                            expectedIndent = checkLine.match(/^(\s*)/)?.[1]?.length || 0;
                                            break;
                                        }
                                    }
                                    
                                    foundArrayStart = true;
                                    break;
                                }
                            }
                        }
                    }
                    
                    if (foundArrayStart) break;
                }
            }
            
            // Now count objects from the array start to the object containing the clicked line
            if (arrayStartLine > 0 && expectedIndent >= 0 && objectStartLine > 0) {
                arrayItemIndex = -1; // Start at -1, will increment to 0 for first object
                
                // Count objects from array start up to and including the object containing the clicked line
                for (let j = arrayStartLine; j <= objectStartLine; j++) {
                    const checkLine = outputLines[j];
                    const checkTrimmed = checkLine.trim();
                    const checkIndent = checkLine.match(/^(\s*)/)?.[1]?.length || 0;
                    
                    // Check if this line starts a new object at array level
                    if (checkTrimmed.startsWith('{') && checkIndent === expectedIndent) {
                        arrayItemIndex++;
                        // If this is the object containing our clicked line, stop counting
                        if (j === objectStartLine) {
                            break;
                        }
                    }
                }
                
            } else {
            }
            
            // If we found an array item index, find the match with that order
            if (arrayStartLine > 0 && arrayItemIndex >= 0) {
                // Use the array item index directly as match order
                const targetMatchOrder = arrayItemIndex;
                
                
                // Find match with matching order
                const foundMatch = matches.find(m => m.matchOrder === targetMatchOrder);
                if (foundMatch) {
                    match = foundMatch;
                } else if (targetMatchOrder < matches.length) {
                    // Fallback: use match at target match order
                    match = matches[targetMatchOrder];
                } else {
                }
            } else {
            }
        }
    }
    
    const inputEditor = getInputEditor();
    if (!inputEditor) {
        return [];
    }
    
    // Navigate to the line (adjust for off-by-one if needed)
    // The match.lineNumber is 1-indexed, so it should be correct
    // But if user reports it's one line too much, we might need to adjust
    const targetLine = match.lineNumber;
    
    // Check if resultPath contains a variable name (e.g., "version-info*.file-name")
    // If so, we should highlight just that variable, not the whole match
    // A variable of a record at the root ("" ResultPath) has a one-segment
    // path, so any last segment that names one of the match's variables is
    // tried.
    const pathParts = parseResultPath(resultPath);
    const variableName = pathParts.length > 0 ? pathParts[pathParts.length - 1].key : null;
    
    let highlightRange;
    if (variableName) {
        // Find the variable in the source map match
        const inputSourceMap = sourceMapNavigationData.sourceMap?.Inputs?.[sourceMapNavigationData.inputName];
        if (inputSourceMap && inputSourceMap.Lines) {
            const lineMapping = inputSourceMap.Lines[targetLine - 1];
            if (lineMapping && lineMapping.Matches) {
                // Find the match that corresponds to this match info
                const sourceMatch = lineMapping.Matches.find(m => 
                    m.StartCol === match.startCol && 
                    (m.GroupName || '') === (match.groupName || '')
                );
                
                if (sourceMatch && sourceMatch.Variables && sourceMatch.Variables[variableName]) {
                    // Highlight just the variable range
                    const varRange = sourceMatch.Variables[variableName];
                    highlightRange = new monaco.Range(
                        targetLine, 
                        varRange.StartCol + 1, 
                        targetLine, 
                        varRange.EndCol + 1
                    );
                }
            }
        }
    }
    
    // If we didn't find a variable range, highlight the whole match
    if (!highlightRange) {
        highlightRange = new monaco.Range(match.lineNumber, match.startCol + 1, match.lineNumber, match.endCol + 1);
    }
    
    inputEditor.setPosition({ lineNumber: targetLine, column: highlightRange.startColumn });
    inputEditor.revealLineInCenter(targetLine);
    
    // Highlight the match range or variable range
    const decorations = inputEditor.deltaDecorations([], [{
        range: highlightRange,
        options: {
            className: 'source-map-hover-highlight',
            zIndex: decorationZ('hoverHighlight'),
            hoverMessage: { value: `Group: ${escapeMarkdown(match.groupName || 'unnamed')}, Pattern: ${match.patternIndex}${variableName ? `, Variable: ${escapeMarkdown(variableName)}` : ''}` }
        }
    }]);
    
    // Store decoration ID for cleanup
    return decorations;
}

/**
 * Apply source map decorations to input editor
 * @param {Object} sourceMap - Source map data
 * @param {string} inputName - Input name (default: 'Default_Input')
 * @param {Object} [targetModel] - the input's Monaco model (default: the input editor's)
 * @returns {string[]} Decoration IDs for later removal
 */
function applySourceMapDecorations(sourceMap, inputName = 'Default_Input', targetModel = null) {
    if (!inputEditor || !sourceMap || !sourceMap.Inputs) {
        return [];
    }
    
    const inputSourceMap = sourceMap.Inputs[inputName];
    if (!inputSourceMap || !inputSourceMap.Lines) {
        return [];
    }
    
    const model = targetModel || inputEditor.getModel();
    if (!model || model.isDisposed()) {
        return [];
    }
    const decorations = [];
    
    const maxLineCount = model.getLineCount();
    
    // Track which line numbers we've already decorated to avoid duplicates
    const decoratedLines = new Set();
    
    // Apply decorations for each line
    // Use lineMapping.LineNumber (0-indexed) instead of array index
    inputSourceMap.Lines.forEach((lineMapping, lineIndex) => {
        // Skip if lineMapping is invalid or empty
        if (!lineMapping) {
            return;
        }
        
        // Use the LineNumber from the source map (0-indexed) and convert to 1-based for Monaco
        const lineNumber = (lineMapping.LineNumber !== undefined && lineMapping.LineNumber !== null) 
            ? lineMapping.LineNumber + 1 
            : lineIndex + 1; // Fallback to array index if LineNumber not set
        
        // Check if line exists - skip if beyond actual line count or invalid
        if (lineNumber < 1 || lineNumber > maxLineCount) {
            return; // Skip non-existent or invalid lines
        }
        
        // Skip if we've already decorated this line number (avoid duplicates)
        if (decoratedLines.has(lineNumber)) {
            return;
        }
        
        // Mark this line as decorated
        decoratedLines.add(lineNumber);
        
        const line = model.getLineContent(lineNumber);
        const lineLength = line ? line.length : 0;
        
        // Use the last column of the line to ensure decoration spans wrapped lines
        const endColumn = Math.max(1, lineLength + 1);
        
        if (lineMapping.Matched) {
            // Matched line - add gutter marker
            // Use range that spans the entire line (including wrapped parts) for proper glyph margin display
            const groupNames = lineMapping.Matches && lineMapping.Matches.length > 0
                ? lineMapping.Matches.map(m => escapeMarkdown(m.GroupName || 'unnamed')).join(', ')
                : 'matched';
            
            decorations.push({
                range: new monaco.Range(lineNumber, 1, lineNumber, endColumn),
                options: {
                    glyphMarginClassName: 'source-map-matched-gutter',
                    glyphMarginHoverMessage: { value: `Matched by group: ${groupNames}` },
                    glyphMarginLane: monaco.editor.GlyphMarginLane.Left,
                    stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges
                }
            });
            
            // Add decorations for each match on this line
            if (lineMapping.Matches && lineMapping.Matches.length > 0) {
                lineMapping.Matches.forEach((match, matchIdx) => {
                    // Validate column positions
                    // Source map uses 0-indexed columns (StartCol inclusive, EndCol exclusive)
                    // Monaco uses 1-indexed columns (both start and end inclusive)
                    const startCol = Math.max(0, Math.min(match.StartCol, lineLength));
                    const endCol = Math.max(startCol, Math.min(match.EndCol, lineLength));
                    
                    
                    // Convert to Monaco's 1-indexed system: startCol+1, endCol (since EndCol is exclusive in source map)
                    if (endCol > startCol && startCol >= 0) {
                        // Match decoration with click handler
                        const resultPath = match.ResultPath || match.GroupName || '';
                        const clickHandler = resultPath ? () => navigateToResultPath(resultPath, null, templateIndexOf(match, sourceMapNavigationData.templateNames) ?? inputItemInOutput()) : null;
                        
                        decorations.push({
                            range: new monaco.Range(lineNumber, startCol + 1, lineNumber, endCol + 1),
                            options: {
                                className: 'source-map-match-highlight',
                                zIndex: decorationZ('matchHighlight'),
                                hoverMessage: { 
                                    value: `Group: ${escapeMarkdown(match.GroupName || 'unnamed')}, Pattern: ${match.PatternIndex}${match.TemplateLine ? `, Template line: ${match.TemplateLine}` : ''}${resultPath ? `, Path: ${escapeMarkdown(resultPath)}` : ''}\nClick to navigate to result`
                                },
                                glyphMarginClassName: 'source-map-clickable',
                                stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges
                            }
                        });
                        
                        // Variable decorations
                        if (match.Variables) {
                            Object.entries(match.Variables).forEach(([varName, varRange]) => {
                                // Source map uses 0-indexed columns (StartCol inclusive, EndCol exclusive)
                                // Monaco uses 1-indexed columns (both start and end inclusive)
                                const varStartCol = Math.max(0, Math.min(varRange.StartCol, lineLength));
                                const varEndCol = Math.max(varStartCol, Math.min(varRange.EndCol, lineLength));
                                
                                // Convert to Monaco's 1-indexed system: varStartCol+1, varEndCol+1
                                if (varEndCol > varStartCol && varStartCol >= 0) {
                                    decorations.push({
                                        range: new monaco.Range(lineNumber, varStartCol + 1, lineNumber, varEndCol + 1),
                                        options: {
                                            className: 'source-map-variable-highlight',
                                            zIndex: decorationZ('variableHighlight'),
                                            hoverMessage: { value: `Variable: ${escapeMarkdown(varName)}` }
                                        }
                                    });
                                }
                            });
                        }
                    }
                });
            }
        } else {
            // Unmatched line - add gutter marker
            // Use range that spans the entire line (including wrapped parts) for proper glyph margin display
            decorations.push({
                range: new monaco.Range(lineNumber, 1, lineNumber, endColumn),
                options: {
                    glyphMarginClassName: 'source-map-unmatched-gutter',
                    glyphMarginHoverMessage: { value: 'No match found for this line' },
                    glyphMarginLane: monaco.editor.GlyphMarginLane.Left,
                    stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges
                }
            });
        }
    });
    
    // Group Highlight: a whole-line background over each group match's line
    // range (with its descendants', broken around other groups' records),
    // alternating shades between siblings, and an edge on each segment's
    // first line: solid on a record's first, dashed on the rest
    // (highlight-colors.js). Whole-line decorations are drawn under the
    // match and variable highlights.
    if (typeof HighlightColors !== 'undefined') {
        HighlightColors.sourceMapGroupRanges(inputSourceMap, maxLineCount).forEach(r => {
            const cls = HighlightColors.groupRangeClasses(r);
            decorations.push({
                range: new monaco.Range(r.startLine, 1, r.endLine, 1),
                options: {
                    isWholeLine: true,
                    className: cls.band,
                    zIndex: decorationZ('groupHighlight'),
                    stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges
                }
            });
            decorations.push({
                range: new monaco.Range(r.startLine, 1, r.startLine, 1),
                options: {
                    isWholeLine: true,
                    className: cls.edge,
                    zIndex: decorationZ('groupHighlight'),
                    stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges
                }
            });
        });
    }

    // Filter out any decorations that reference invalid line numbers (safety check)
    const validDecorations = decorations.filter(dec => {
        const range = dec.range;
        return range && range.startLineNumber >= 1 && range.startLineNumber <= maxLineCount;
    });
    
    
    // Log a sample of decorations for debugging
    validDecorations.slice(0, 20).forEach((dec, i) => {
        const opts = dec.options || {};
    });
    
    // Apply decorations using deltaDecorations
    const decorationIds = model.deltaDecorations([], validDecorations);
    return decorationIds;
}

/**
 * Find result path at a given position in output editor
 * @param {Object} model - Monaco model
 * @param {Object} position - Position {lineNumber, column}
 * @returns {string|null} Result path or null
 */
/**
 * A source-map ResultPath with key as one of its keys. A path with the
 * whole key comes first, so "lag-4:1629" finds the path of that key and not
 * one of "lag-4" (#184); only when no path has it is a key read as its
 * ":"-separated parts ("cms:show-cable-modem" for "cms"). With loose, a
 * path a part of whose key contains key, or whose first part key contains,
 * is taken last.
 * @param {string} key - an unescaped key
 * @param {boolean} loose
 * @returns {string|null}
 */
function resultPathWithKey(key, loose) {
    const paths = Object.keys(sourceMapNavigationData.resultPathToMatches);
    const keysOf = paths.map(p => parseResultPath(p).map(seg => seg.key));
    for (let i = 0; i < paths.length; i++) {
        if (keysOf[i].includes(key)) {
            return paths[i];
        }
    }
    for (let i = 0; i < paths.length; i++) {
        if (keysOf[i].flatMap(k => k.split(':')).includes(key)) {
            return paths[i];
        }
    }
    if (loose) {
        for (let i = 0; i < paths.length; i++) {
            const parts = keysOf[i].flatMap(k => k.split(':'));
            if (keysOf[i].some(k => k.includes(key)) || (parts.length > 0 && key.includes(parts[0]))) {
                return paths[i];
            }
        }
    }
    return null;
}

function findResultPathAtPosition(model, position) {
    if (!model || !position) {
        return null;
    }
    
    const lineNumber = position.lineNumber;
    const column = position.column;
    const line = model.getLineContent(lineNumber);
    
    if (!line) {
        return null;
    }
    
    // The exact path of the JSON key under the cursor, as a ResultPath
    // (keys escaped), when the source map has it
    const exactPath = resultPathAt(model.getValue(), lineNumber, column);
    if (exactPath !== null && sourceMapNavigationData.resultPathToMatches[exactPath]) {
        return exactPath;
    }
    
    // Try to extract JSON key at this position
    // Look for quoted strings that might be keys
    const jsonKeyRegex = /"([^"]+)":/g;
    let match;
    let bestMatch = null;
    let bestKey = null;
    
    while ((match = jsonKeyRegex.exec(line)) !== null) {
        const keyStart = match.index + 1; // The opening quote
        const keyEnd = match.index + match[0].length - 1; // The closing quote
        
        if (column >= keyStart && column <= keyEnd) {
            const key = decodeJSONKey(match[1]);
            // Check if this key exists in our result path mapping
            if (sourceMapNavigationData.resultPathToMatches[escapeResultPathKey(key)]) {
                return escapeResultPathKey(key);
            }
            // Store as potential match
            bestMatch = match;
            bestKey = key;
        }
    }
    
    // If we found a key but it's not in our mapping, try to find parent path
    if (bestKey) {
        // Try to build full path by looking at parent lines
        const fullPath = buildFullResultPath(model, lineNumber, bestKey);
        if (fullPath && sourceMapNavigationData.resultPathToMatches[fullPath]) {
            return fullPath;
        }
        
        // Try to match by checking if any result path contains this key
        // This handles nested paths like "cms:show-cable-modem.modem-entry*" where
        // the JSON has nested keys "cms" -> "show-cable-modem" -> "modem-entry*"
        const found = resultPathWithKey(bestKey, true);
        if (found !== null) {
            return found;
        }
        
        // Return the key anyway - might match a group name
        return escapeResultPathKey(bestKey);
    }
    
    // Try YAML key format
    // The key runs to the first ":" followed by whitespace, so a key with
    // ":" in it ("lag-4:1629") is read whole; a quoted key is unquoted
    // (yamlKeyOfLine).
    const yamlKey = yamlKeyOfLine(line);
    if (yamlKey && column <= yamlKey.end) {
        const key = yamlKey.key;
        if (sourceMapNavigationData.resultPathToMatches[escapeResultPathKey(key)]) {
            return escapeResultPathKey(key);
        }
        const fullPath = buildFullResultPath(model, lineNumber, key);
        if (fullPath && sourceMapNavigationData.resultPathToMatches[fullPath]) {
            return fullPath;
        }
        
        // Try to match by checking if any result path contains this key
        const found = resultPathWithKey(key, false);
        if (found !== null) {
            return found;
        }
        
        return escapeResultPathKey(key);
    }
    
    return null;
}

/**
 * Count which array item index a line is within
 * @param {Object} model - Monaco model
 * @param {number} arrayKeyLine - Line number where the array key is (1-based)
 * @param {number} targetLine - Line number we're trying to find the index for (1-based)
 * @returns {number} Array index (0-based)
 */
function countArrayItemIndex(model, arrayKeyLine, targetLine) {
    // Start from the line after the array key (where '[' should be or on the same line)
    let arrayStartLine = arrayKeyLine;
    
    // Find where the '[' is
    const keyLine = model.getLineContent(arrayKeyLine);
    if (!keyLine.includes('[')) {
        // '[' might be on the next line
        for (let i = arrayKeyLine + 1; i <= arrayKeyLine + 3 && i <= model.getLineCount(); i++) {
            if (model.getLineContent(i).includes('[')) {
                arrayStartLine = i;
                break;
            }
        }
    }
    
    // Count object opens ('{') at the array item indent level
    // Find the expected indent for array items
    let expectedIndent = -1;
    for (let i = arrayStartLine; i <= targetLine && i <= model.getLineCount(); i++) {
        const line = model.getLineContent(i);
        const trimmed = line.trim();
        if (trimmed.startsWith('{')) {
            expectedIndent = line.match(/^\s*/)?.[0]?.length || 0;
            break;
        }
    }
    
    if (expectedIndent < 0) {
        return 0;
    }
    
    // Count how many array items (objects at the expected indent) come before targetLine
    let itemIndex = 0;
    
    for (let i = arrayStartLine; i <= targetLine && i <= model.getLineCount(); i++) {
        const line = model.getLineContent(i);
        const indent = line.match(/^\s*/)?.[0]?.length || 0;
        const trimmed = line.trim();
        
        if (trimmed.startsWith('{') && indent === expectedIndent) {
            if (i < targetLine) {
                // This is an object start before our target line
                // Check if the target is within this object
                let depth = 1;
                let containsTarget = false;
                for (let j = i + 1; j <= targetLine && j <= model.getLineCount(); j++) {
                    const checkLine = model.getLineContent(j);
                    for (const ch of checkLine) {
                        if (ch === '{') depth++;
                        if (ch === '}') depth--;
                    }
                    if (depth === 0) {
                        // Object closed before target line
                        break;
                    }
                    if (j === targetLine) {
                        containsTarget = true;
                    }
                }
                if (containsTarget) {
                    // Target is within this object - return current index
                    return itemIndex;
                }
                itemIndex++;
            } else if (i === targetLine) {
                // Target line IS the object start
                return itemIndex;
            }
        }
    }
    
    return itemIndex;
}

/**
 * Build full result path by looking at parent structure
 * @param {Object} model - Monaco model
 * @param {number} lineNumber - Current line number
 * @param {string} key - Current key
 * @returns {string|null} Full path or null
 */
function buildFullResultPath(model, lineNumber, key) {
    // Build a full path including array indices
    // For "serial" inside smms[0], we need to return "show_system_detail.smms[0].serial"
    
    const currentLine = model.getLineContent(lineNumber);
    let currentIndent = currentLine.match(/^\s*/)?.[0]?.length || 0;
    
    // Build path parts with array indices
    const pathParts = [];
    let targetLine = lineNumber;
    let targetKey = key;
    let targetIndent = currentIndent;
    
    // Start with the clicked key. Keys are escaped as in a ResultPath
    // (escapeResultPathKey), so the path compares with the source map's.
    pathParts.unshift(escapeResultPathKey(targetKey));
    
    // Walk backwards to find parent keys and array structures
    for (let i = lineNumber - 1; i >= 1; i--) {
        const line = model.getLineContent(i);
        if (!line) continue;
        
        const indent = line.match(/^\s*/)?.[0]?.length || 0;
        const trimmed = line.trim();
        
        // If this line has less indent than our target, it's a potential parent
        if (indent < targetIndent) {
            // Check if this line is an array start or object key
            const jsonKeyMatch = line.match(/"([^"]+)":\s*(\[)?/);
            if (jsonKeyMatch) {
                const parentKey = escapeResultPathKey(decodeJSONKey(jsonKeyMatch[1]));
                const isArray = jsonKeyMatch[2] === '[';
                
                if (isArray) {
                    // This key starts an array - we need to count which item we're in
                    const arrayIndex = countArrayItemIndex(model, i, targetLine);
                    pathParts.unshift(`${parentKey}[${arrayIndex}]`);
                } else {
                    pathParts.unshift(parentKey);
                }
                
                // Check if this path exists in our mapping
                const fullPath = pathParts.join('.');
                if (sourceMapNavigationData.resultPathToMatches[fullPath]) {
                    return fullPath;
                }
                
                // Stop if we've gone too far up (top level)
                if (indent === 0) {
                    break;
                }
                
                // Update for next iteration
                targetIndent = indent;
                targetLine = i;
            } else if (trimmed === '{') {
                // This is an object start, look for its key
                continue;
            }
        }
    }
    
    // Return the full path we built
    if (pathParts.length > 0) {
        const fullPath = pathParts.join('.');
        
        // Check if this path exists in our mapping
        if (sourceMapNavigationData.resultPathToMatches[fullPath]) {
            return fullPath;
        }
        // Return it anyway - might be a valid nested path
        return fullPath;
    }
    
    return null;
}

/**
 * Apply source map decorations to output editor (highlight clickable keys)
 * @param {Object} sourceMap - Source map data
 * @param {Object} resultData - Result data structure
 * @returns {string[]} Decoration IDs for later removal
 */
function applySourceMapOutputDecorations(sourceMap, resultData) {
    if (!outputEditor || !sourceMap || !resultData) {
        return [];
    }
    
    const model = outputEditor.getModel();
    if (!model) {
        return [];
    }
    
    const decorations = [];
    const content = model.getValue();
    const lines = content.split('\n');
    
    // Track which line+column combinations we've already decorated to avoid duplicates
    const decoratedPositions = new Set();
    
    // Get all keys that might have matches (extract unique last parts from result paths)
    const resultPaths = Object.keys(sourceMapNavigationData.resultPathToMatches);
    
    const keysToSearch = new Set();
    resultPaths.forEach(resultPath => {
        const pathParts = parseResultPath(resultPath);
        if (pathParts.length > 0) {
            // Add the last part (the actual property name), unescaped,
            // without an array index ("smms[0]" -> "smms")
            keysToSearch.add(pathParts[pathParts.length - 1].key);
        }
    });
    
    // For each line, find JSON keys and determine their full path
    for (let i = 0; i < lines.length; i++) {
        const line = lines[i];
        const lineNumber = i + 1; // Monaco is 1-indexed
        
        // Find all JSON keys on this line
        const keyRegex = /"([^"]+)"\s*:/g;
        let match;
        
        while ((match = keyRegex.exec(line)) !== null) {
            const key = decodeJSONKey(match[1]);
            
            // Check if this key is one we care about (has source map matches)
            if (!keysToSearch.has(key)) {
                continue;
            }
            
            // The full path of this occurrence: exact from the JSON, else
            // built from the lines above it
            let fullPath = resultPathAt(content, lineNumber, match.index + 2);
            if (fullPath === null || !sourceMapNavigationData.resultPathToMatches[fullPath]) {
                fullPath = buildFullResultPath(model, lineNumber, key);
            }
            
            // Check if this full path has matches in our source map
            if (fullPath && sourceMapNavigationData.resultPathToMatches[fullPath]) {
                const positionKey = `${lineNumber}:${match.index}`;
                if (!decoratedPositions.has(positionKey)) {
                    decoratedPositions.add(positionKey);
                    
                    const matchStr = match[0];
                    const closingQuoteIndex = matchStr.indexOf('"', 1);
                    if (closingQuoteIndex > 0) {
                        const keyStart = match.index + 1;
                        const keyEnd = match.index + closingQuoteIndex + 2;
                        decorations.push({
                            range: new monaco.Range(lineNumber, keyStart, lineNumber, keyEnd),
                            options: {
                                className: 'source-map-clickable-key',
                                zIndex: decorationZ('outputGroupHighlight'),
                                hoverMessage: { value: `Click to navigate to input (${escapeMarkdown(fullPath)})` },
                                stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges
                            }
                        });
                    }
                }
            }
        }
    }
    
    // Apply decorations
    const decorationIds = outputEditor.deltaDecorations([], decorations);
    return decorationIds;
}

/**
 * Clear source map decorations from input editor
 * @param {string[]} decorationIds - Decoration IDs to remove
 * @param {Object} [model] - the model they are on (default: the input editor's)
 */
function clearSourceMapDecorations(decorationIds, model = null) {
    if (!inputEditor || !decorationIds || decorationIds.length === 0) {
        return;
    }
    const m = model || inputEditor.getModel();
    if (m && !m.isDisposed()) {
        m.deltaDecorations(decorationIds, []);
    }
}

/**
 * Set YANG validation error markers in template editor
 * @param {Object} validationResults - Validation results by group name
 */
function setYANGValidationErrors(validationResults) {
    if (!templateEditor) return;
    
    const model = templateEditor.getModel();
    const templateText = model.getValue();
    const markers = [];
    
    // Parse validation results and find corresponding group lines
    for (const [groupName, result] of Object.entries(validationResults)) {
        if (!result || (!result.Errors || result.Errors.length === 0) && (!result.Warnings || result.Warnings.length === 0)) {
            continue;
        }
        
        // Find the group tag in the template
        const groupRegex = new RegExp(`<group[^>]*name=["']${groupName.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}["'][^>]*>`, 'i');
        const match = templateText.match(groupRegex);
        if (!match) {
            // Try to find without name attribute (anonymous groups)
            continue;
        }
        
        // Find line number for this group
        const beforeMatch = templateText.substring(0, match.index);
        const lineNumber = (beforeMatch.match(/\n/g) || []).length + 1;
        
        // Add error markers
        if (result.Errors && result.Errors.length > 0) {
            for (const error of result.Errors) {
                markers.push({
                    severity: monaco.MarkerSeverity.Error,
                    startLineNumber: lineNumber,
                    startColumn: 1,
                    endLineNumber: lineNumber,
                    endColumn: 999,
                    message: `YANG Validation Error (${groupName}): ${error.Message || error.message || 'Validation failed'}${error.Field ? ` - Field: ${error.Field}` : ''}`
                });
            }
        }
        
        // Add warning markers
        if (result.Warnings && result.Warnings.length > 0) {
            for (const warning of result.Warnings) {
                markers.push({
                    severity: monaco.MarkerSeverity.Warning,
                    startLineNumber: lineNumber,
                    startColumn: 1,
                    endLineNumber: lineNumber,
                    endColumn: 999,
                    message: `YANG Validation Warning (${groupName}): ${warning.Message || warning.message || 'Validation warning'}${warning.Field ? ` - Field: ${warning.Field}` : ''}`
                });
            }
        }
    }
    
    monaco.editor.setModelMarkers(model, 'yang-validation', markers);
}

// Initialize when DOM is ready
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initMonacoEditor);
} else {
    initMonacoEditor();
}


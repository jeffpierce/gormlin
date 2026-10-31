// Monaco is bundled locally: the editor worker is a Vite worker chunk, tokenizers are lazy
// chunks. Only the editor-core pieces a read-only diff needs are registered.
import EditorWorker from 'monaco-editor/editor/editor.worker?worker';
import * as monaco from 'monaco-editor/editor/editor.api';
import '../../../node_modules/monaco-editor/esm/vs/base/browser/ui/codicons/codicon/codicon.css';
import '../../../node_modules/monaco-editor/esm/vs/base/browser/ui/codicons/codicon/codicon-modifiers.css';
import 'monaco-editor/editor/browser/coreCommands';
import 'monaco-editor/editor/browser/widget/codeEditor/codeEditorWidget';
import 'monaco-editor/editor/browser/widget/diffEditor/diffEditor.contribution';
import 'monaco-editor/editor/contrib/find/browser/findController';
import 'monaco-editor/editor/contrib/toggleTabFocusMode/browser/toggleTabFocusMode';
import './monacoLanguages';

const environment = { getWorker: (_id: string, label: string) => {
  if (label !== 'editorWorkerService') throw new Error(`monaco asked for the "${label}" worker; only the editor worker is bundled`);
  return new EditorWorker();
} };
(self as unknown as { MonacoEnvironment: typeof environment }).MonacoEnvironment = environment;

export { monaco };

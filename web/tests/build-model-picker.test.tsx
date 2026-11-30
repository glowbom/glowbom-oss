import { expect, test } from 'bun:test';
import { Children, isValidElement, type ReactNode } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { BuildModelPicker } from '../src/components/BuildModelPicker';
import { buildPickerGroups } from '../src/lib/agent-model-selection';
import { hookRunner } from './helpers/react-hook-runner';

const groups = buildPickerGroups([
  { id: 'opencode-go/twin', name: 'Twin', provider: 'Go', images: false, connection: { route: 'opencode', type: 'account' } },
  { id: 'opencode/twin', name: 'Twin', provider: 'OpenCode Zen', images: false, connection: { route: 'opencode', type: 'api-key' } },
]);
const props = { groups, value: 'opencode-go/twin', currentLabel: 'Choose a model', disabled: false, loading: false, onChange() {}, onSettings() {}, onRefresh() {} };

test('the collapsed picker identifies a Go model even after its connection disappears', () => {
  expect(renderToStaticMarkup(<BuildModelPicker {...props} />)).toContain('OpenCode Go · Twin');
  expect(renderToStaticMarkup(<BuildModelPicker {...props} groups={[]} />)).toContain('OpenCode Go · twin (unavailable)');
});

function find(node: ReactNode, matches: (element: any) => boolean): any {
  for (const child of Children.toArray(node)) {
    if (child && typeof child === 'object' && 'containerInfo' in child && 'children' in child) {
      const match = find(child.children as ReactNode, matches);
      if (match) return match;
    }
    if (!isValidElement<{ children?: ReactNode }>(child)) continue;
    if (matches(child)) return child;
    const match = find(child.props.children, matches);
    if (match) return match;
  }
}

test('group labels distinguish duplicate names and keyboard selection submits the exact connection', () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window');
  const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document');
  Object.defineProperty(globalThis, 'window', { configurable: true, value: new EventTarget() });
  Object.defineProperty(globalThis, 'document', { configurable: true, value: Object.assign(new EventTarget(), { body: { nodeType: 1 }, getElementById: () => null }) });
  const selections: string[] = [];
  let refreshing = false;
  let refreshCount = 0;
  const view = hookRunner(() => BuildModelPicker({ ...props, loading: refreshing, onRefresh: () => refreshCount++, onChange: next => selections.push(next) }));
  try {
    find(view.render(), el => el.props.id === 'build-model-picker').props.onClick();
    let tree = view.render();
    expect(find(tree, el => el.props['aria-label'] === 'OpenCode Console · API key')).toBeTruthy();
    expect(find(tree, el => el.props['aria-label'] === 'OpenCode Go · Account')).toBeTruthy();
    expect(find(tree, el => el.props['aria-selected'] === true).props.id).toBe(find(tree, el => el.props.role === 'listbox').props['aria-activedescendant']);
    const refresh = () => find(tree, el => el.props['aria-label'] === 'Refresh models');
    refresh().props.onClick();
    refreshing = true;
    tree = view.render();
    expect(refresh().props['aria-disabled']).toBe(true);
    expect(refresh().props.disabled).toBeUndefined();
    refresh().props.onClick();
    expect(refreshCount).toBe(1);
    const key = (key: string) => {
      find(tree, el => el.props.role === 'listbox').props.onKeyDown({ key, preventDefault() {} });
      tree = view.render();
    };
    key('ArrowUp');
    expect(selections).toEqual([]);
    key('Enter');
    expect(selections).toEqual(['opencode/twin']);
    expect(find(tree, el => el.props.role === 'dialog')).toBeUndefined();
  } finally {
    view.unmount();
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow);
    else Reflect.deleteProperty(globalThis, 'window');
    if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument);
    else Reflect.deleteProperty(globalThis, 'document');
  }
});

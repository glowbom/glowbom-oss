import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react';
import { createPortal } from 'react-dom';
import { modelBuildAgent, recordedBuildModel, type BuildModelGroup } from '../lib/agent-model-selection';
import { chatModelOptionLabel } from '../lib/chat';
import { modelConnectionTypeLabel, modelGroupDisplayLabel } from '../lib/model-display';
import { OPENCODE_DEFAULT_MODEL_VALUE } from '../lib/opencode-model-recommendation';
import { stackMenuPosition } from '../lib/stack-menu-position';
import './build-model-picker.css';

type Props = {
  groups: BuildModelGroup[];
  value: string;
  currentLabel: string;
  loading: boolean;
  disabled: boolean;
  error?: string;
  onChange(id: string): void;
  onSettings(): void;
  onRefresh(): void;
};

export function BuildModelPicker({ groups, value, currentLabel, loading, disabled, error, onChange, onSettings, onRefresh }: Props) {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const search = useRef({ text: '', at: 0 });
  const [open, setOpen] = useState(false);
  const [activeID, setActiveID] = useState('');
  const models = groups.flatMap(group => group.models);
  const selectedGroup = groups.find(group => group.models.some(model => model.id === value));
  const selected = selectedGroup?.models.find(model => model.id === value);
  const hasDefault = models.some(model => modelBuildAgent(model.id) === 'opencode');
  const isDefault = value === OPENCODE_DEFAULT_MODEL_VALUE && hasDefault;
  const options = hasDefault ? [{ id: OPENCODE_DEFAULT_MODEL_VALUE, name: 'OpenCode default' }, ...models] : models;
  const index = Math.max(0, options.findIndex(model => model.id === activeID));
  const selectedName = selected && selectedGroup ? [selectedGroup.label, selected.name || selected.id].join(' · ') : '';
  const unavailable = !!value && !selected && !isDefault && !loading && !error;
  const caption = selectedName || (value ? recordedBuildModel(value) + (unavailable ? ' (unavailable)' : '') : currentLabel || (loading ? 'Loading models…' : 'Choose a model'));
  const shown = open && !disabled;

  function toggle() {
    if (!shown) {
      setActiveID(value);
      search.current = { text: '', at: 0 };
    }
    setOpen(!shown);
  }

  function close() {
    setOpen(false);
    trigger.current?.focus();
  }

  function choose(next: string) {
    close();
    onChange(next);
  }

  useEffect(() => { if (disabled) setOpen(false); }, [disabled]);

  useLayoutEffect(() => {
    if (!shown) return;
    const place = () => {
      const anchor = trigger.current?.getBoundingClientRect();
      const menu = panel.current;
      if (!anchor || !menu) return;
      const visual = window.visualViewport;
      const viewport = { width: visual?.width || window.innerWidth, height: visual?.height || window.innerHeight, left: visual?.offsetLeft || 0, top: visual?.offsetTop || 0 };
      const contentHeight = menu.offsetHeight + (list.current ? list.current.scrollHeight - list.current.clientHeight : 0);
      const position = stackMenuPosition(anchor, viewport, contentHeight);
      Object.assign(menu.style, { left: position.left + 'px', top: position.top + 'px', width: position.width + 'px', maxHeight: position.maxHeight + 'px' });
    };
    const onScroll = (event: Event) => { if (!(event.target instanceof Node) || !panel.current?.contains(event.target)) place(); };
    place();
    window.addEventListener('resize', place);
    window.addEventListener('scroll', onScroll, true);
    window.visualViewport?.addEventListener('resize', place);
    window.visualViewport?.addEventListener('scroll', place);
    return () => {
      window.removeEventListener('resize', place);
      window.removeEventListener('scroll', onScroll, true);
      window.visualViewport?.removeEventListener('resize', place);
      window.visualViewport?.removeEventListener('scroll', place);
    };
  }, [shown, groups, error, loading]);

  useLayoutEffect(() => {
    if (!shown) return;
    const firstControl = list.current?.childElementCount ? list.current : panel.current?.querySelector<HTMLElement>('button');
    firstControl?.focus({ preventScroll: true });
    const outside = (event: Event) => {
      const target = event.target as Node;
      if (!trigger.current?.contains(target) && !panel.current?.contains(target)) setOpen(false);
    };
    document.addEventListener('pointerdown', outside);
    document.addEventListener('focusin', outside);
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('focusin', outside); };
  }, [shown]);

  useLayoutEffect(() => {
    if (shown) document.getElementById(id + '-option-' + index)?.scrollIntoView({ block: 'nearest' });
  }, [id, index, shown]);

  function navigate(event: KeyboardEvent<HTMLDivElement>) {
    if (!options.length) return;
    let next = index;
    switch (event.key) {
      case 'ArrowDown': next = (index + 1) % options.length; break;
      case 'ArrowUp': next = (index + options.length - 1) % options.length; break;
      case 'Home': next = 0; break;
      case 'End': next = options.length - 1; break;
      case 'Enter': case ' ': event.preventDefault(); choose(options[index]!.id); return;
      default: {
        if (event.key.length !== 1 || event.ctrlKey || event.altKey || event.metaKey) return;
        const now = Date.now();
        const key = event.key.toLowerCase();
        const previous = now - search.current.at < 700 ? search.current.text : '';
        const text = previous === key ? key : previous + key;
        search.current = { text, at: now };
        const start = text.length === 1 ? index + 1 : index;
        for (let step = 0; step < options.length; step++) {
          const candidate = (start + step) % options.length;
          const model = options[candidate]!;
          if (model.name.toLowerCase().startsWith(text) || model.id.toLowerCase().startsWith(text)) { next = candidate; break; }
        }
      }
    }
    event.preventDefault();
    setActiveID(options[next]!.id);
  }

  let optionIndex = 0;
  function option(modelID: string, label: string) {
    const itemIndex = optionIndex++;
    return <div key={modelID} role="option" aria-selected={value === modelID} id={id + '-option-' + itemIndex}
      className={'build-model-option' + (index === itemIndex ? ' active' : '')}
      onClick={() => choose(modelID)}>
      <span aria-hidden="true" className="build-model-check">{value === modelID ? '✓' : ''}</span>
      <span>{label}</span>
    </div>;
  }

  return <>
    <button className="input build-model-picker" id="build-model-picker" type="button" ref={trigger} disabled={disabled}
      aria-label={'Build model: ' + caption} aria-haspopup="dialog" aria-controls={shown ? id : undefined} aria-expanded={shown} title={caption}
      onClick={toggle} onKeyDown={event => {
        if (!shown && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) { event.preventDefault(); toggle(); }
      }}>
      <span>{caption}</span>
      <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="m4 6 4 4 4-4" /></svg>
    </button>
    {shown && createPortal(
      <div role="dialog" className="build-model-panel" aria-labelledby={id + '-title'} id={id} ref={panel}
        onKeyDown={event => { if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); } }}>
        <header><strong id={id + '-title'}>Choose model</strong>
          <button type="button" aria-label="Refresh models" title="Refresh models" aria-disabled={loading} onClick={() => { if (!loading) onRefresh(); }}>
            <svg width="17" height="17" fill="none" viewBox="0 0 20 20" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M16.7 9.2a6.7 6.7 0 1 0-1.8 5.1M16.7 4.7v4.5h-4.5" /></svg>
          </button>
        </header>
        {error && <p className="build-model-error" role="alert">{error}</p>}
        {unavailable && <p role="status">Your selected model is unavailable. Reconnect it or choose another model.</p>}
        <div role="listbox" aria-label="Build models" ref={list} tabIndex={options.length ? 0 : -1}
          aria-activedescendant={options.length ? id + '-option-' + index : undefined} className="build-model-list" onKeyDown={navigate}>
          {hasDefault && option(OPENCODE_DEFAULT_MODEL_VALUE, 'OpenCode default')}
          {groups.map(group => <div role="group" key={modelGroupDisplayLabel(group.label, group.connectionType)} aria-label={modelGroupDisplayLabel(group.label, group.connectionType)}>
            <div className="build-model-heading" aria-hidden="true">
              {group.label}{group.connectionType && <span>{modelConnectionTypeLabel(group.connectionType)}</span>}
            </div>
            {group.models.map(model => option(model.id, chatModelOptionLabel(model)))}
          </div>)}
        </div>
        {!options.length && !error && <p role="status">{loading ? 'Loading models…' : 'No connected build models.'}</p>}
        <footer><button type="button" onClick={() => { close(); onSettings(); }}>Model settings…</button></footer>
      </div>, trigger.current?.closest('dialog') || document.body)}
  </>;
}

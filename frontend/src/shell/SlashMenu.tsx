import { useEffect } from 'react';
import './SlashMenu.css';
import { SLASH_ALL_ROW, slashRowName } from './slashCommands';
import type { SlashMenu as SlashMenuState } from './useSlashMenu';

/** The slash-command listbox. Focus stays in the composer; the composer's aria-activedescendant names the active option. */
export function SlashMenu({ menu }: { readonly menu: SlashMenuState }) {
  const { open, active, optionId } = menu;
  useEffect(() => {
    if (open) document.getElementById(optionId(active))?.scrollIntoView?.({ block: 'nearest' });
  }, [open, active, optionId]);
  if (!open) return null;
  return (
    <div className="gormlinSlashMenu__anchor">
      <div className="gormlinSlashMenu" id={menu.listId} role="listbox" aria-label="Slash commands">
        {menu.rows.map((row, index) => (
          <div key={row === SLASH_ALL_ROW ? row : row.text} id={optionId(index)} role="option" aria-selected={index === active}
            aria-label={slashRowName(row)} className="gormlinSlashMenu__row" data-active={index === active}
            onMouseDown={(event) => event.preventDefault()} onClick={() => menu.choose(index, 'click')}>
            {row === SLASH_ALL_ROW
              ? <span className="gormlinSlashMenu__text">{slashRowName(row)}</span>
              : <><span className="gormlinSlashMenu__text">{row.text}</span><span className="gormlinSlashMenu__desc">{row.description}</span></>}
          </div>
        ))}
      </div>
    </div>
  );
}

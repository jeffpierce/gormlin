import {
  type ButtonHTMLAttributes,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
  useCallback,
  useId,
  useState,
} from 'react';
import '../focus/focus.css';
import '../target-size/target-size.css';
import './form.css';

export interface ToggleProps
  extends Omit<
    ButtonHTMLAttributes<HTMLButtonElement>,
    'children' | 'value' | 'onChange'
  > {
  /** Visible text that also supplies the switch's accessible name. */
  readonly label: ReactNode;
  readonly description?: ReactNode;
  readonly checked?: boolean;
  readonly defaultChecked?: boolean;
  readonly onCheckedChange?: (checked: boolean) => void;
  /** Marks a changed-but-not-yet-saved field with the tokenised dirty treatment. */
  readonly dirty?: boolean;
}

function joinIds(...ids: Array<string | undefined>): string | undefined {
  const result = ids.filter((id): id is string => id !== undefined && id !== '');
  return result.length === 0 ? undefined : result.join(' ');
}

export function Toggle({
  label,
  description,
  checked,
  defaultChecked = false,
  onCheckedChange,
  dirty = false,
  className,
  id,
  type = 'button',
  disabled = false,
  onClick,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  ...buttonProps
}: ToggleProps) {
  const generatedId = useId().replace(/:/g, '');
  const controlId = id ?? `gormlin-toggle-${generatedId}`;
  const labelId = `${controlId}-label`;
  const descriptionId = description === undefined ? undefined : `${controlId}-description`;
  const dirtyId = dirty ? `${controlId}-dirty` : undefined;
  const [uncontrolledChecked, setUncontrolledChecked] = useState(defaultChecked);
  const [announcement, setAnnouncement] = useState('');
  const isControlled = checked !== undefined;
  const currentChecked = checked ?? uncontrolledChecked;
  const describedBy = joinIds(ariaDescribedBy, descriptionId, dirtyId);

  const handleClick = useCallback(
    (event: ReactMouseEvent<HTMLButtonElement>) => {
      onClick?.(event);
      if (event.defaultPrevented || disabled) return;

      const nextChecked = !currentChecked;
      if (!isControlled) setUncontrolledChecked(nextChecked);
      onCheckedChange?.(nextChecked);
      setAnnouncement(nextChecked ? 'On' : 'Off');
    },
    [currentChecked, disabled, isControlled, onCheckedChange, onClick],
  );

  return (
    <div className={['toggle', dirty ? 'toggle--dirty' : undefined, className].filter(Boolean).join(' ')}>
      <button
        {...buttonProps}
        id={controlId}
        type={type}
        className="toggle__control target-size"
        role="switch"
        aria-checked={currentChecked}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabel === undefined ? ariaLabelledBy ?? labelId : ariaLabelledBy}
        aria-describedby={describedBy}
        disabled={disabled}
        onClick={handleClick}
      >
        <span className="toggle__track" aria-hidden="true">
          <span className="toggle__thumb" />
        </span>
      </button>
      <div className="toggle__copy">
        <span id={labelId} className="toggle__label">
          {label}
          {dirty ? (
            <>
              <span className="toggle__dirty-dot" aria-hidden="true" />
              <span className="toggle__dirty-word" aria-hidden="true">Unsaved</span>
            </>
          ) : null}
        </span>
        {description !== undefined ? (
          <span id={descriptionId} className="toggle__description">
            {description}
          </span>
        ) : null}
      </div>
      {dirty ? (
        <span id={dirtyId} className="toggle__sr-only">
          Unsaved change
        </span>
      ) : null}
      <span className="toggle__sr-only" role="status" aria-live="polite" aria-atomic="true">
        {announcement}
      </span>
    </div>
  );
}

export default Toggle;

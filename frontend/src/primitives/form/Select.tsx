import {
  type ChangeEvent,
  type ReactNode,
  type SelectHTMLAttributes,
  useId,
  useState,
} from 'react';
import '../focus/focus.css';
import '../target-size/target-size.css';
import './form.css';

export interface SelectOption {
  readonly value: string;
  readonly label: ReactNode;
  readonly disabled?: boolean;
}

export interface SelectProps
  extends Omit<
    SelectHTMLAttributes<HTMLSelectElement>,
    'children' | 'value' | 'defaultValue'
  > {
  /** Visible text associated with the native select. */
  readonly label: ReactNode;
  readonly description?: ReactNode;
  readonly options?: readonly SelectOption[];
  readonly children?: ReactNode;
  readonly value?: string;
  readonly defaultValue?: string;
  readonly onValueChange?: (value: string) => void;
  readonly onChange?: (event: ChangeEvent<HTMLSelectElement>) => void;
  /** Applies the Admin changed-field dot and border without caller colours. */
  readonly dirty?: boolean;
}

function joinIds(...ids: Array<string | undefined>): string | undefined {
  const result = ids.filter((id): id is string => id !== undefined && id !== '');
  return result.length === 0 ? undefined : result.join(' ');
}

export function Select({
  label,
  description,
  options,
  children,
  value,
  defaultValue,
  onValueChange,
  onChange,
  dirty = false,
  className,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  onBlur,
  onFocus,
  ...selectProps
}: SelectProps) {
  const generatedId = useId().replace(/:/g, '');
  const controlId = id ?? `gormlin-select-${generatedId}`;
  const labelId = `${controlId}-label`;
  const descriptionId = description === undefined ? undefined : `${controlId}-description`;
  const dirtyId = dirty ? `${controlId}-dirty` : undefined;
  const [announcement, setAnnouncement] = useState('');
  const describedBy = joinIds(ariaDescribedBy, descriptionId, dirtyId);

  const handleChange = (event: ChangeEvent<HTMLSelectElement>) => {
    const selectedLabel = event.currentTarget.selectedOptions[0]?.textContent?.trim();
    setAnnouncement(
      selectedLabel === undefined || selectedLabel === ''
        ? 'Selection changed'
        : `Selected ${selectedLabel}`,
    );
    onValueChange?.(event.currentTarget.value);
    onChange?.(event);
  };

  return (
    <div className={['select', dirty ? 'select--dirty' : undefined, className].filter(Boolean).join(' ')}>
      <label className="select__label" htmlFor={controlId}>
        <span id={labelId}>
          {label}
          {dirty ? (
            <>
              <span className="select__dirty-dot" aria-hidden="true" />
              <span className="select__dirty-word" aria-hidden="true">Unsaved</span>
            </>
          ) : null}
        </span>
      </label>
      <span className="select__control-wrap">
        <select
          {...selectProps}
          id={controlId}
          className="select__control target-size"
          aria-label={ariaLabel}
          aria-labelledby={ariaLabel === undefined ? ariaLabelledBy ?? labelId : ariaLabelledBy}
          aria-describedby={describedBy}
          {...(value === undefined ? { defaultValue } : { value })}
          onChange={handleChange}
          onBlur={onBlur}
          onFocus={onFocus}
        >
          {options?.map((option) => (
            <option key={option.value} value={option.value} disabled={option.disabled}>
              {option.label}
            </option>
          ))}
          {children}
        </select>
        <span className="select__chevron" aria-hidden="true" />
      </span>
      {description !== undefined ? (
        <span id={descriptionId} className="select__description">
          {description}
        </span>
      ) : null}
      {dirty ? (
        <span id={dirtyId} className="select__sr-only">
          Unsaved change
        </span>
      ) : null}
      <span className="select__sr-only" role="status" aria-live="polite" aria-atomic="true">
        {announcement}
      </span>
    </div>
  );
}

export default Select;

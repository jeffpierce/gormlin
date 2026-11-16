import type { ReactElement } from 'react';

export function CloseIcon(): ReactElement { return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="m3 3 8 8M11 3l-8 8" /></svg>; }
export function PlusIcon(): ReactElement { return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="M7 2v10M2 7h10" /></svg>; }
export function ArrowIcon({ direction }: { readonly direction: 'back' | 'forward' }): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d={direction === 'back' ? 'm10 3-5 5 5 5' : 'm6 3 5 5-5 5'} /></svg>; }
export function ReloadIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M13 7a5 5 0 1 0 1 3" /><path d="M13 3v4H9" /></svg>; }
export function HomeIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2 7.5L8 2l6 5.5V13a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V7.5z" strokeWidth="1.3" strokeLinejoin="round" /><path d="M6.5 14V10h3v4" strokeWidth="1.3" strokeLinejoin="round" /></svg>; }
export function LockIcon(): ReactElement { return <svg viewBox="0 0 14 14" aria-hidden="true"><rect x="2" y="6" width="10" height="7" rx="1" /><path d="M4 6V4.5a3 3 0 0 1 6 0V6" /></svg>; }
/** The go arrow: the Send button on the bar, and the page glyph of the intent chip. */
export function ArrowRightIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2 8h11M9.6 4.4 13.2 8l-3.6 3.6" /></svg>; }
export function SendIcon(): ReactElement { return <ArrowRightIcon />; }
export function BookmarkIcon({ filled }: { readonly filled: boolean }): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true" className={filled ? 'browser-chrome__bookmark-icon--filled' : undefined}><path d="M8 1.8 9.9 5.65l4.25.62-3.08 3 .73 4.23L8 11.5l-3.8 2 .73-4.23-3.08-3 4.25-.62L8 1.8Z" /></svg>; }
export function PinIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5.5 2h5l-.6 4 2 2v1H4.1v-1l2-2-.6-4ZM8 9v5" /></svg>; }
export function AnswerIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m8 2 1.4 4.6L14 8l-4.6 1.4L8 14l-1.4-4.6L2 8l4.6-1.4L8 2Z" /></svg>; }

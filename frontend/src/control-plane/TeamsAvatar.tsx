import type { CSSProperties } from 'react';

export function avatarInitials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return '?';
  return (parts.length === 1 ? parts[0].slice(0, 2) : `${parts[0][0]}${parts[parts.length - 1][0]}`).toUpperCase();
}

const hueFor = (id: string): number => [...id].reduce((total, char) => total + char.charCodeAt(0), 0) % 360;

export function TeamsAvatar({ name, identity, size = 'md' }: { readonly name: string; readonly identity?: string; readonly size?: 'sm' | 'md' }) {
  const hue = hueFor(identity ?? name);
  const style = { '--avatar-hue': hue } as CSSProperties;
  return <span className={`gormlin-avatar-pair teamsAvatar teamsAvatar--${size}`} style={style} aria-hidden="true">{avatarInitials(name)}</span>;
}

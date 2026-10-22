/** Inventory updates may fulfill an explicit request, never create a new one. */
export class ComposerModelMenuFocus {
  private pendingKey: string | null = null;

  request(key: string): void { this.pendingKey = key; }
  cancel(): void { this.pendingKey = null; }

  flush(firstKey: string | undefined, lookup: (key: string) => { focus(): void } | undefined): void {
    if (this.pendingKey === null) return;
    const key = this.pendingKey || firstKey;
    if (!key) return;
    const node = lookup(key);
    if (!node) return;
    this.pendingKey = null;
    node.focus();
  }
}

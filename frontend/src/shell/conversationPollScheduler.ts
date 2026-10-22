type PollTask = {
  readonly id: string;
  readonly run: () => Promise<void>;
  readonly promise: Promise<void>;
  readonly resolve: () => void;
  readonly reject: (cause: unknown) => void;
};

/** Bounded, coalescing scheduler for attached conversation background sweeps. */
export class ConversationPollScheduler {
  private readonly tasks = new Map<string, PollTask>();
  private readonly waiting: string[] = [];
  private running = 0;
  private selectedId: string | null = null;
  private preferSelected = true;
  private active = false;

  constructor(private readonly concurrency = 2) {}

  resume(): void { this.active = true; this.pump(); }

  pause(): void {
    this.active = false;
    for (const id of this.waiting) {
      const task = this.tasks.get(id);
      if (task) { this.tasks.delete(id); task.resolve(); }
    }
    this.waiting.length = 0;
  }

  schedule(id: string, selectedId: string | null, run: () => Promise<void>): Promise<void> {
    this.selectedId = selectedId;
    const existing = this.tasks.get(id);
    if (existing) return existing.promise;
    const task = this.add(id, run);
    this.pump();
    return task.promise;
  }

  scheduleBatch(ids: readonly string[], selectedId: string | null, run: (id: string) => Promise<void>): void {
    this.selectedId = selectedId;
    for (const id of ids) if (!this.tasks.has(id)) this.add(id, () => run(id));
    this.pump();
  }

  private add(id: string, run: () => Promise<void>): PollTask {
    let resolve!: () => void, reject!: (cause: unknown) => void;
    const promise = new Promise<void>((yes, no) => { resolve = yes; reject = no; });
    void promise.catch(() => undefined);
    const task = { id, run, promise, resolve, reject };
    this.tasks.set(id, task);
    this.waiting.push(id);
    return task;
  }

  private takeNext(): PollTask | undefined {
    if (this.waiting.length === 0) return undefined;
    let index = -1;
    if (this.preferSelected && this.selectedId !== null) index = this.waiting.indexOf(this.selectedId);
    if (index >= 0) this.preferSelected = false;
    else {
      index = this.selectedId === null || this.preferSelected
        ? 0 : this.waiting.findIndex((id) => id !== this.selectedId);
      if (index < 0) index = 0;
      this.preferSelected = this.waiting[index] !== this.selectedId;
    }
    const [id] = this.waiting.splice(index, 1);
    return this.tasks.get(id);
  }

  private pump(): void {
    while (this.active && this.running < this.concurrency && this.waiting.length > 0) {
      const task = this.takeNext();
      if (!task) continue;
      this.running++;
      let result: Promise<void>;
      try { result = task.run(); } catch (cause) { result = Promise.reject(cause); }
      const finish = () => {
        if (this.tasks.get(task.id) === task) this.tasks.delete(task.id);
        this.running--;
        this.pump();
      };
      void result.then(() => { task.resolve(); finish(); }, (cause) => { task.reject(cause); finish(); });
    }
  }
}

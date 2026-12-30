// Page-body edit history lives only in the active editor's memory. The
// current body is also held by the page model; the budget counts retained
// previous/future strings conservatively as UTF-16 code units.
export class BodyHistory {
  constructor({ maxEntries = 100, maxBytes = 16 * 1024 * 1024, coalesceMs = 650 } = {}) {
    this.maxEntries = maxEntries;
    this.maxBytes = maxBytes;
    this.coalesceMs = coalesceMs;
    this.reset("");
  }

  reset(body) {
    this.current = body;
    this.past = [];
    this.future = [];
    this.bytes = 0;
    this.breakGroup();
  }

  breakGroup() {
    this.group = null;
    this.at = 0;
  }

  cost(body) { return body.length * 2; }
  get canUndo() { return this.past.length > 0; }
  get canRedo() { return this.future.length > 0; }

  push(stack, body) {
    stack.push(body);
    this.bytes += this.cost(body);
  }

  pop(stack) {
    const body = stack.pop();
    this.bytes -= this.cost(body);
    return body;
  }

  clear(stack) {
    for (const body of stack) this.bytes -= this.cost(body);
    stack.length = 0;
  }

  trim() {
    while (this.past.length + this.future.length > this.maxEntries || this.bytes > this.maxBytes) {
      // Keep the most immediate undo/redo steps; remove the far end of
      // the longer stack. Empty the stacks if a single snapshot is too big.
      const stack = this.past.length >= this.future.length ? this.past : this.future;
      if (!stack.length) break;
      this.bytes -= this.cost(stack.shift());
    }
  }

  record(next, group = null, now = Date.now()) {
    if (next === this.current) return false;
    const coalesce = group !== null && group === this.group && this.canUndo &&
      now >= this.at && now - this.at <= this.coalesceMs;
    this.clear(this.future);
    if (!coalesce) this.push(this.past, this.current);
    this.current = next;
    this.group = group;
    this.at = now;
    this.trim();
    return true;
  }

  step(redo = false) {
    const from = redo ? this.future : this.past;
    const to = redo ? this.past : this.future;
    if (!from.length) return null;
    const next = this.pop(from);
    this.push(to, this.current);
    this.current = next;
    this.breakGroup();
    this.trim();
    return next;
  }
}

// Native typing in a single edit surface may coalesce. Paste, format,
// structural changes and programmatic edits each remain discrete actions.
export function typingGroup(event, group) {
  return event && /^(insertText|insertCompositionText|deleteCompositionText|deleteContentBackward|deleteContentForward)$/.test(event.inputType)
    ? group : null;
}

// Idle preload and foreground refresh share a request until it settles.
export function singleFlight<T>(read: () => Promise<T>) {
  let pending: Promise<T> | undefined;
  return (force = false): Promise<T> => {
    if (pending && !force) return pending;
    // An explicit refresh needs a sample taken after the action. Publish in order.
    const next = (pending ?? Promise.resolve()).then(read, read).finally(() => {
      if (pending === next) pending = undefined;
    });
    pending = next;
    return next;
  };
}

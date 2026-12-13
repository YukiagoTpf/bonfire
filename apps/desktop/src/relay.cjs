function online(context) {
  return !context?.retired && context?.wire?.welcomed === true && context.wire.socket?.readyState === 1;
}

function relayOffers(target, contexts, paired) {
  const offers = [];
  for (const source of contexts) {
    const proxy = source.record;
    if (!proxy || proxy.id === target.id || paired(proxy.id) !== proxy || !online(source)) continue;
    const linked = source.wire.linked.get(target.id);
    if (linked?.relay) offers.push({ source, waiting: linked.waiting });
  }
  return offers;
}

function updateLinks(wire, update) {
  if (!update.full && !update.replaceSpaces && !update.spaces.length) return false;
  const next = new Map();
  if (update.spaces.length <= 1024) {
    for (const link of update.spaces) {
      if (/^[A-Za-z0-9_-]{1,128}$/.test(link.hubId)) next.set(link.hubId, { relay: link.relay, waiting: link.waiting });
    }
  }
  if (next.size === wire.linked.size && [...next].every(([id, link]) => {
    const previous = wire.linked.get(id);
    return previous?.relay === link.relay && previous.waiting === link.waiting;
  })) return false;
  wire.linked = next;
  return true;
}

module.exports = { online, relayOffers, updateLinks };

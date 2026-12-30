// What a tapped notification, or the product interface, asks the launcher to
// show. It carries no authority: the machine must already be approved on this
// device and decides by itself which routes it accepts.
const open = /^#open=([A-Za-z0-9_-]{43})&route=([^&#]{1,900})$/;

// A path of the product, never an address: "//host" is another site.
export const isRoute = value => typeof value === "string" && /^\/(?![/\\])[^\s\\]{0,511}$/.test(value);

export function parseLaunchIntent(fragment) {
  if (fragment === "#notifications") return Object.freeze({notifications: true});
  const match = typeof fragment === "string" ? open.exec(fragment) : null;
  if (!match) return null;
  let route;
  try {route = decodeURIComponent(match[2]);} catch {return null;}
  return isRoute(route) ? Object.freeze({open: match[1], route}) : null;
}

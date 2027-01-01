// SVG text for Paseo's Icon. Keep this module free of imports: the tests run it
// with Node.

// Herdr paints an icon as a shape in one color. An SVG here gets that from
// `currentColor`: every fill takes it, except inside a mask, which only sets
// the shape.
export const tinted = (svg: string) =>
  svg.slice(svg.indexOf("<svg")).replace(/<mask.*?<\/mask>| fill="(?!none)[^"]*"/gs, part => part.startsWith("<mask") ? part : ' fill="currentColor"');

// Gives one drawing of an icon its own IDs. On a web page all copies share
// them, and a hidden tab's copy would take the gradients and masks away from
// the visible one.
export const withIDs = (svg: string, id: string) =>
  svg.replace(/( id="|url\(#)/g, "$1" + id.replace(/\W/g, "") + "-");

// The two arcs of the mod's ring(): a full circle and the share in use.
export function ringSvg(percent: number, size: number, t: { border: string; amber: string }): string {
  const c = size / 2, stroke = size > 24 ? 5 : 2, radius = c - stroke / 2;
  const arc = (value: number, color: string) => {
    if (!(value > 0)) return "";
    const angle = 2 * Math.PI * Math.min(value, 99.99) / 100;
    return `<path d="M${c} ${c - radius}A${radius} ${radius} 0 ${value > 50 ? 1 : 0} 1 ${c + radius * Math.sin(angle)} ${c - radius * Math.cos(angle)}" fill="none" stroke="${color}" stroke-width="${stroke}"/>`;
  };
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${size} ${size}">${arc(100, t.border)}${arc(percent, percent >= 80 ? t.amber : "#66a8f3")}</svg>`;
}

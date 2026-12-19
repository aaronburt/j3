import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { Markdown } from "./markdown";

const render = (text: string) => renderToStaticMarkup(<Markdown text={text} />);

describe("Markdown links", () => {
  it("renders http(s) and mailto links as anchors that open safely", () => {
    const html = render("see [docs](https://example.com/a) or [mail](mailto:a@example.com)");
    expect(html).toContain('href="https://example.com/a"');
    expect(html).toContain('rel="noreferrer noopener"');
    expect(html).toContain('href="mailto:a@example.com"');
  });

  it("leaves other schemes as plain text", () => {
    for (const href of ["javascript:alert(1)", "JaVaScRiPt:alert(1)", "data:text/html,hi", "vbscript:x"]) {
      const html = render(`[click](${href})`);
      expect(html).not.toContain("<a");
      expect(html).toContain("[click]");
    }
  });

  it("escapes raw HTML", () => {
    const html = render('<img src=x onerror="alert(1)">');
    expect(html).not.toContain("<img");
    expect(html).toContain("&lt;img");
  });
});

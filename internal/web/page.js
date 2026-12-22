// Runs in an isolated world of the page: it shares the DOM with the page's
// scripts but not their JavaScript globals, so they cannot see or change the
// element registry below. The page still controls every label and attribute, so
// everything returned here is untrusted.
(function (token) {
  if (window.__jammy) return;

  var MAX_ELEMENTS = 120;
  var MAX_LABEL = 80;
  var MAX_VALUE = 200;
  var MAX_FIELDS = 20;
  var MAX_OPTIONS = 15;
  var SELECTOR =
    "a[href],area[href],button,input,textarea,select,summary,[contenteditable=''],[contenteditable='true']," +
    "[role=button],[role=link],[role=checkbox],[role=radio],[role=tab],[role=menuitem],[role=option],[role=switch],[onclick]";
  var SENSITIVE_AUTOCOMPLETE = /(^|\s)(cc-[a-z-]+|current-password|new-password|one-time-code)(\s|$)/;
  var SENSITIVE_NAME = /passw|passwd|pwd|cvc|cvv|card.?num|cardnumber|one.?time|otp(?![a-z])|ssn(?![a-z])/i;

  var ids = new WeakMap();
  var nodes = new Map();
  var next = 0;

  // Read through prototype getters: an input named "action" or "elements"
  // would otherwise shadow the form's own property (DOM clobbering).
  function getter(proto, name) {
    var get = Object.getOwnPropertyDescriptor(proto, name).get;
    return function (el) { return get.call(el); };
  }
  var formElements = getter(HTMLFormElement.prototype, "elements");

  function attr(el, name) { return Element.prototype.getAttribute.call(el, name); }
  function tag(el) { return String(el.localName || "").toLowerCase(); }
  function clean(s, max) {
    s = String(s == null ? "" : s).replace(/[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u2028-\u202e\u2066-\u2069]+/g, " ").replace(/\s+/g, " ").trim();
    return s.length > max ? s.slice(0, max) + "…" : s;
  }
  function inputType(el) {
    return tag(el) === "input" ? String(attr(el, "type") || "text").toLowerCase() : "";
  }
  function absolute(raw) {
    try { return new URL(raw, document.baseURI).href; } catch (e) { return ""; }
  }
  function visible(el) {
    if (!el.getClientRects().length) return false;
    var style = getComputedStyle(el);
    return style.visibility !== "hidden" && style.display !== "none" && style.opacity !== "0";
  }
  function sensitive(el) {
    var type = inputType(el);
    if (type === "password" || type === "file") return true;
    var tagName = tag(el);
    if (tagName !== "input" && tagName !== "textarea" && tagName !== "select") return false;
    if (SENSITIVE_AUTOCOMPLETE.test(String(attr(el, "autocomplete") || "").toLowerCase())) return true;
    return SENSITIVE_NAME.test((attr(el, "name") || "") + " " + (attr(el, "id") || ""));
  }
  function kindOf(el) {
    var t = tag(el);
    var role = String(attr(el, "role") || "").toLowerCase();
    var type = inputType(el);
    if (t === "input") {
      if (type === "hidden") return "";
      if (type === "checkbox" || type === "radio") return type;
      if (type === "submit" || type === "button" || type === "reset" || type === "image") return "button";
      if (type === "file") return "file";
      return "textbox";
    }
    if (t === "textarea") return "textbox";
    if (t === "select") return "select";
    if (el.isContentEditable) return "textbox";
    if ((t === "a" || t === "area") && (!role || role === "link")) {
      var raw = attr(el, "href") || "";
      var url = absolute(raw);
      // Only a real address counts as a link: following it is a plain
      // navigation. "#", "javascript:" and the like run page code instead.
      if (raw.charAt(0) !== "#" && /^https?:/i.test(url)) return "link";
      return "button";
    }
    if (role === "checkbox" || role === "radio") return role;
    return "button";
  }
  // captionOf is a <label>'s own words, without the text of a control inside it.
  function captionOf(node) {
    var out = "";
    for (var child = node.firstChild; child; child = child.nextSibling) {
      if (child.nodeType === 3) out += child.nodeValue;
      else if (child.nodeType === 1 && !/^(input|select|textarea|script|style)$/.test(tag(child))) out += " " + captionOf(child);
    }
    return out;
  }
  function labelOf(el) {
    var text = attr(el, "aria-label");
    if (!text) {
      var by = attr(el, "aria-labelledby");
      if (by) {
        text = by.split(/\s+/).map(function (id) {
          var ref = document.getElementById(id);
          return ref ? ref.textContent : "";
        }).join(" ");
      }
    }
    if (!text && el.labels && el.labels.length) text = captionOf(el.labels[0]);
    var t = tag(el);
    if (!text && t === "input" && kindOf(el) === "button") text = attr(el, "value") || attr(el, "alt");
    if (!text && t !== "input" && t !== "select" && t !== "textarea") text = el.innerText;
    if (!text) text = attr(el, "placeholder") || attr(el, "title") || attr(el, "name");
    if (!text) {
      var img = el.querySelector && el.querySelector("img[alt]");
      if (img) text = attr(img, "alt");
    }
    return clean(text, MAX_LABEL);
  }
  function valueOf(el) {
    if (sensitive(el)) return el.value ? "(hidden)" : "";
    var t = tag(el);
    if (t === "select") return clean(Array.from(el.selectedOptions || []).map(function (o) { return o.label; }).join(", "), MAX_VALUE);
    if (t === "input" || t === "textarea") return clean(el.value, MAX_VALUE);
    if (el.isContentEditable) return clean(el.innerText, MAX_VALUE);
    return "";
  }
  function submits(el) {
    var t = tag(el);
    if (t === "button") return String(attr(el, "type") || "submit").toLowerCase() === "submit";
    var type = inputType(el);
    return type === "submit" || type === "image";
  }
  function fieldsOf(form) {
    var out = [];
    var controls = formElements(form);
    for (var i = 0; i < controls.length && out.length < MAX_FIELDS; i++) {
      var c = controls[i];
      var type = inputType(c);
      var t = tag(c);
      if (t !== "input" && t !== "textarea" && t !== "select") continue;
      if (type === "hidden" || type === "submit" || type === "button" || type === "reset" || type === "image") continue;
      if ((type === "checkbox" || type === "radio") && !c.checked) continue;
      var value = valueOf(c);
      if (!value) continue;
      out.push({ name: labelOf(c) || clean(attr(c, "name"), MAX_LABEL), value: value });
    }
    return out;
  }
  function describe(ref, el) {
    var kind = kindOf(el);
    var d = { ref: ref, kind: kind, label: labelOf(el) };
    if (kind === "link") d.href = absolute(attr(el, "href"));
    if (kind === "textbox" || kind === "select") d.value = valueOf(el);
    if (kind === "checkbox" || kind === "radio") d.checked = !!(el.checked || attr(el, "aria-checked") === "true");
    if (kind === "select") {
      d.options = Array.from(el.options || []).slice(0, MAX_OPTIONS).map(function (o) { return clean(o.label, MAX_LABEL); });
    }
    if (sensitive(el)) d.protected = true;
    if (el.disabled) d.disabled = true;
    var form = el.form || null;
    if (form && (submits(el) || kind === "textbox")) {
      var override = submits(el) ? el : null;
      var action = (override && attr(override, "formaction")) || attr(form, "action") || document.location.href;
      d.action = clean(absolute(action), 300);
      d.method = String((override && attr(override, "formmethod")) || attr(form, "method") || "get").toLowerCase() === "post" ? "post" : "get";
      if (submits(el)) {
        d.submits = true;
        d.fields = fieldsOf(form);
      }
    }
    return d;
  }
  function walk(root, out) {
    var all = root.querySelectorAll("*");
    for (var i = 0; i < all.length && out.length < MAX_ELEMENTS; i++) {
      var el = all[i];
      if (el.matches(SELECTOR) && kindOf(el) && visible(el)) out.push(el);
      if (el.shadowRoot) walk(el.shadowRoot, out);
    }
  }
  function lookup(ref) {
    var el = nodes.get(ref);
    return el && el.isConnected ? el : null;
  }
  function fire(el, type) { el.dispatchEvent(new Event(type, { bubbles: true, composed: true })); }

  window.__jammy = {
    token: token,
    // snapshot lists visible interactive elements. A node keeps its ref for as
    // long as the document lives, and refs below start are never reused, so an
    // old ref can never point at a different element.
    snapshot: function (start) {
      if (start > next) next = start;
      var found = [];
      if (document.body) walk(document, found);
      var elements = found.map(function (el) {
        var ref = ids.get(el);
        if (ref === undefined) {
          ref = ++next;
          ids.set(el, ref);
          nodes.set(ref, el);
        }
        return describe(ref, el);
      });
      return { elements: elements, next: next, more: found.length >= MAX_ELEMENTS };
    },
    describe: function (ref) {
      var el = lookup(ref);
      return el ? describe(ref, el) : null;
    },
    click: function (ref) {
      var el = lookup(ref);
      if (!el) return "gone";
      if (el.disabled) return "disabled";
      // Keep the result in this tab.
      if (attr(el, "target")) el.setAttribute("target", "_self");
      if (attr(el, "formtarget")) el.setAttribute("formtarget", "_self");
      if (el.form && attr(el.form, "target")) el.form.setAttribute("target", "_self");
      el.scrollIntoView({ block: "center", inline: "center" });
      HTMLElement.prototype.click.call(el);
      return "";
    },
    fill: function (ref, value) {
      var el = lookup(ref);
      if (!el) return "gone";
      var kind = kindOf(el);
      if (sensitive(el)) return "protected";
      if (el.disabled || el.readOnly) return "disabled";
      el.scrollIntoView({ block: "center", inline: "center" });
      el.focus();
      if (kind === "select") {
        var want = String(value).trim().toLowerCase();
        var match = Array.from(el.options).find(function (o) {
          return o.label.trim().toLowerCase() === want || o.value.toLowerCase() === want;
        });
        if (!match) return "no such option";
        match.selected = true;
      } else if (kind === "textbox") {
        var t = tag(el);
        if (t === "input" || t === "textarea") {
          var proto = t === "input" ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
          Object.getOwnPropertyDescriptor(proto, "value").set.call(el, value);
        } else {
          el.textContent = value;
        }
      } else {
        return "not a text field or list; use browser_click";
      }
      fire(el, "input");
      fire(el, "change");
      return "";
    },
    focused: function (ref) {
      var el = lookup(ref);
      if (!el) return false;
      el.focus();
      var root = el.getRootNode();
      return root.activeElement === el;
    },
  };
})

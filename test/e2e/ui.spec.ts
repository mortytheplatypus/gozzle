import { test, expect } from "@playwright/test";

const container = (name: string, state: string) =>
  ({ id: name, names: ["/" + name], image: "nginx", state, status: state, created: 1700000000 });

const line = (message: string) =>
  `data: ${JSON.stringify({ container: "web", stream: "stdout", time: "2026-12-22T04:30:01.000000000Z", message })}\n\n`;

test("lists containers and streams the selected one's logs", async ({ page }) => {
  await page.goto("/");

  const containers = page.getByRole("list");
  await expect(containers.getByRole("button")).toHaveText(["web", "worker", "ccc333ccc333"]);

  await containers.getByRole("button", { name: "web" }).click();

  const logs = page.getByRole("log");
  await expect(page).toHaveURL(/container=web/);
  await expect(page.getByRole("main").locator("strong")).toHaveText("web");
  await expect(page.getByRole("status")).toHaveText("running");
  await expect(page.getByRole("status")).toHaveCSS("color", "rgb(21, 128, 61)");
  await expect(logs).toContainText("history 01");
  await expect(logs.locator(".stderr .message")).toHaveText("history 10");
  await expect(logs.locator(".stderr .stream")).toHaveText("err");
  await expect(logs).toContainText("live 1");
});

test("a container without a name is listed by its short id", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: "ccc333ccc333" }).click();

  await expect(page).toHaveURL(/container=ccc333ccc333/);
  await expect(page.getByRole("log")).toContainText("history 10");
});

test("the container list refreshes by itself", async ({ page }) => {
  let list: object[] | null = [container("web", "running"), container("worker", "running")];
  await page.route("/api/containers", (route) =>
    list ? route.fulfill({ json: list }) : route.fulfill({ status: 502, body: "Docker unavailable" }));

  await page.clock.install();
  await page.goto("/");
  const buttons = page.getByRole("list").getByRole("button");
  await expect(buttons).toHaveText(["web", "worker"]);
  await buttons.nth(1).focus();

  list = [container("new", "running"), container("worker", "exited")];
  await page.clock.runFor(5000);
  await expect(buttons).toHaveText(["new", "worker"]);
  await expect(buttons.nth(1)).toHaveClass("exited");
  await expect(buttons.nth(1)).toBeFocused();

  list = null;
  await page.clock.runFor(5000);
  await expect(page.getByRole("alert")).toHaveText("Can't refresh: Docker unavailable");
  await expect(buttons).toHaveText(["new", "worker"]);

  list = [container("worker", "running")];
  await page.clock.runFor(5000);
  await expect(buttons).toHaveText(["worker"]);
  await expect(buttons.first()).not.toHaveClass("exited");
  await expect(page.getByRole("alert")).toBeHidden();
});

test("a dropped stream reconnects, keeping its lines until then", async ({ page }) => {
  // Ending a response without an "end" event is a dropped connection to the page.
  const replies = [line("one") + line("two"), null, line("one") + line("two") + line("three") + "event: end\ndata: {}\n\n"];
  const urls: string[] = [];
  await page.route("/api/logs/stream?*", (route) => {
    urls.push(route.request().url());
    const body = replies[urls.length - 1];
    return body === null ? route.abort() : route.fulfill({ contentType: "text/event-stream", body });
  });

  await page.clock.install();
  await page.goto("/?container=web&tail=1");
  const messages = page.getByRole("log").locator(".message");
  await expect(page.getByRole("status")).toHaveText("reconnecting");
  await page.clock.runFor(100);
  await expect(messages).toHaveText(["one", "two"]);

  await page.clock.runFor(3000);
  await expect.poll(() => urls.length).toBe(2);
  await expect(page.getByRole("status")).toHaveText("reconnecting");
  await expect(messages).toHaveText(["one", "two"]);

  await expect(async () => {
    await page.clock.runFor(3000);
    await expect(messages).toHaveText(["one", "two", "three"], { timeout: 200 });
  }).toPass();
  expect(urls.length).toBe(3);
  expect(urls[2]).toContain("tail=2");
});

test("logs pick up again when a stopped container restarts", async ({ page }) => {
  let state = "exited";
  let streams = 0;
  await page.route("/api/containers", (route) => route.fulfill({ json: [container("web", state)] }));
  await page.route("/api/logs/stream?*", (route) => {
    streams++;
    const last = streams === 1 ? "" : line("restarted");
    return route.fulfill({
      contentType: "text/event-stream",
      body: line("first") + last + 'event: stopped\ndata: {"container":"web"}\n\nevent: end\ndata: {}\n\n',
    });
  });

  await page.clock.install();
  await page.goto("/?container=web");
  await expect(page.getByRole("status")).toHaveText("stopped");
  await page.clock.runFor(100);
  await expect(page.getByRole("log").locator(".message")).toHaveText(["first"]);

  await page.clock.runFor(5000);
  expect(streams).toBe(1);

  state = "running";
  await expect(async () => {
    await page.clock.runFor(5000);
    await expect(page.getByRole("log").locator(".message")).toHaveText(["first", "restarted"], { timeout: 200 });
  }).toPass();
});

test("a log driver that can't be read is explained and not retried", async ({ page }) => {
  let polls = 0;
  let streams = 0;
  await page.route("/api/containers", (route) => { polls++; return route.fulfill({ json: [container("web", "running")] }); });
  await page.route("/api/logs/stream?*", (route) => {
    streams++;
    return route.fulfill({
      contentType: "text/event-stream",
      body: 'event: warning\ndata: {"container":"web","message":"logging driver does not support reading"}\n\nevent: end\ndata: {}\n\n',
    });
  });

  await page.clock.install();
  await page.goto("/?container=web");
  await expect(page.getByRole("status")).toHaveText("logging driver does not support reading");

  for (const n of [2, 3]) {
    await expect(async () => {
      await page.clock.runFor(5000);
      expect(polls).toBeGreaterThanOrEqual(n);
    }).toPass();
  }
  await expect(page.getByRole("status")).toHaveText("logging driver does not support reading");
  expect(streams).toBe(1);
});

test("log columns line up", async ({ page }) => {
  await page.goto("/?container=worker");

  const messages = page.getByRole("log").locator(".message");
  await expect(messages).toHaveCount(10);

  const lefts = await messages.evaluateAll((els) => els.map((el) => el.getBoundingClientRect().left));
  expect(new Set(lefts).size).toBe(1);
});

test("tail and since reopen the stream with those query params", async ({ page }) => {
  await page.goto("/?container=web&tail=2");

  const logs = page.getByRole("log");
  await expect(page.getByRole("button", { name: "web" })).toHaveAttribute("aria-current", "true");
  await expect(logs).toContainText("history 09");
  await expect(logs).not.toContainText("history 08");

  await page.getByLabel("Tail").fill("4");
  const tailRequest = page.waitForRequest(/\/logs\/stream\?container=web&tail=4$/);
  await page.getByRole("button", { name: "Apply" }).click();
  await tailRequest;
  await expect(page).toHaveURL(/tail=4/);
  await expect(logs).toContainText("history 07");
  await expect(logs).not.toContainText("history 06");

  await page.getByLabel("Since").selectOption({ label: "Last 1 hour" });
  const sinceRequest = page.waitForRequest(/\/logs\/stream\?.*since=/);
  await page.getByRole("button", { name: "Apply" }).click();
  const since = Number(new URL((await sinceRequest).url()).searchParams.get("since"));
  expect(Math.abs(since - (Date.now() / 1000 - 3600))).toBeLessThan(60);
  await expect(page).toHaveURL(/since=1h/);

  await page.reload();
  await expect(page.getByLabel("Since")).toHaveValue("1h");
});

test("filters stay inside a narrow viewport", async ({ page }) => {
  await page.setViewportSize({ width: 520, height: 600 });
  await page.goto("/?container=web");

  for (const control of [page.getByLabel("Tail"), page.getByLabel("Since"), page.getByRole("button", { name: "Apply" })]) {
    const box = await control.boundingBox();
    expect(box!.x + box!.width).toBeLessThanOrEqual(520);
  }
});

test("a stopped container's stream ends", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: "worker" }).click();

  await expect(page.getByRole("status")).toHaveText("stopped");
  await expect(page.getByRole("status")).toHaveCSS("color", "rgb(185, 28, 28)");
  await expect(page.getByRole("log")).toContainText("history 10");
});

test("log text is shown as text, not HTML", async ({ page }) => {
  await page.goto("/?container=worker");

  const logs = page.getByRole("log");
  await expect(logs).toContainText("history 05 <b>not bold</b>");
  await expect(logs.locator("b")).toHaveCount(0);
});

test("theme toggle switches to dark and is remembered", async ({ page }) => {
  await page.goto("/");
  const toggle = page.getByRole("switch", { name: "Dark theme" });
  await expect(toggle).toHaveAttribute("aria-checked", "false");
  await expect(page.locator("body")).toHaveCSS("background-color", "rgb(248, 239, 227)");

  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-checked", "true");
  await expect(page.locator("body")).toHaveCSS("background-color", "rgb(0, 2, 15)");

  await page.reload();
  await expect(toggle).toHaveAttribute("aria-checked", "true");
  await expect(page.locator("body")).toHaveCSS("background-color", "rgb(0, 2, 15)");
});

test("tail above the server's maximum is refused", async ({ page }) => {
  const streams: string[] = [];
  page.on("request", (r) => { if (r.url().includes("/logs/stream")) streams.push(r.url()); });

  await page.goto("/?container=web&tail=90000");
  const tail = page.getByLabel("Tail");
  await expect(tail).toHaveAttribute("max", "5000");
  await expect(tail).toHaveAttribute("placeholder", "100");
  expect(await tail.evaluate((el: HTMLInputElement) => el.validity.rangeOverflow)).toBe(true);

  await tail.fill("90000");
  await page.getByRole("button", { name: "Apply" }).click();
  expect(streams).toEqual([]);

  await tail.fill("5000");
  const ok = page.waitForRequest(/tail=5000/);
  await page.getByRole("button", { name: "Apply" }).click();
  await ok;
});

test("5000 lines draw quickly and the page keeps at most 5000", async ({ page }) => {
  await page.goto("/");

  const ms = await page.evaluate(async () => {
    const started = performance.now();
    for (let i = 0; i < 6000; i++) {
      (window as any).appendLine({ stream: "stdout", time: new Date().toISOString(), message: "line " + i });
    }
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    return performance.now() - started;
  });

  expect(ms).toBeLessThan(3000);
  await expect(page.getByRole("log").locator(".message")).toHaveCount(5000);
  await expect(page.getByRole("log").locator(".message").first()).toHaveText("line 1000");
});

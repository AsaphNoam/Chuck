import React from "react";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { expect, it, vi } from "vitest";
import { useProjects } from "./config";

it("refreshes a mounted project reader on focus without a grid or visibility change", async () => {
  let order = ["A", "B"];
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ app: { group_order: order } }))));
  function Reader() {
    const projects = useProjects();
    return <span>{projects.data?.app.group_order?.join(",")}</span>;
  }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(<QueryClientProvider client={client}><Reader /></QueryClientProvider>);
  await screen.findByText("A,B");
  let release!: () => void;
  const fetchMock = vi.mocked(fetch);
  fetchMock.mockImplementationOnce(async () => {
    await new Promise<void>(resolve => { release = resolve; });
    return new Response(JSON.stringify({ app: { group_order: ["A", "B"] } }));
  });
  fireEvent.focus(window);
  await waitFor(() => expect(release).toBeTypeOf("function"));
  order = ["B", "A"];
  fireEvent.focus(window);
  await waitFor(() => expect(screen.getByText("B,A")).toBeTruthy());
  await act(async () => { release(); });
  expect(screen.getByText("B,A")).toBeTruthy();
  view.unmount();
  client.clear();
  vi.unstubAllGlobals();
});

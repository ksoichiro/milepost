// TaskId splits the prefix and the number into two spans, so getByText of the
// plain ID finds nothing. This matches the tag by its whole text.
export function taskIdText(id: string) {
  return (_content: string, element: Element | null) =>
    element?.getAttribute("data-testid") === "task-id" && element.textContent === id;
}

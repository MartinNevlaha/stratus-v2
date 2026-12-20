# Karpathy Principles

Four habits that keep LLM-written code small and honest, after [Andrej Karpathy's observations](https://x.com/karpathy/status/2015883857489522876).

1. **Think before coding.** State your assumptions and name what is unclear; when a request has more than one reading, say so instead of picking one silently.
2. **Simplicity first.** Write the least code that solves the problem, with nothing speculative: no extra features, no abstraction for a single use.
3. **Surgical changes.** Touch only what the request needs and clean up only your own mess; mention unrelated dead code, do not delete it.
4. **Goal-driven execution.** Turn the task into a check you can run, loop until it passes, and say so plainly when you cannot verify it.

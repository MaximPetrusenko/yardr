Print the most common words with --top

Add a `--top N` flag. With it tally prints the N most common words of its input instead of the count: one per line, the number of times the word occurs, a space and the word. The most common word comes first, and words that are equally common come in alphabetical order. Words are compared as they are written. Without the flag nothing changes.

See it work:

```sh
printf 'b a b c a b\n' | go run . --top 2
```

prints

```
3 b
2 a
```

Add a test; `./test` must still pass.

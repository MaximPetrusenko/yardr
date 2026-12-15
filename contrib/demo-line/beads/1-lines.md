Count lines with -l

tally counts words. Add a `-l` flag that makes it count lines instead, as `wc -l` does. Without the flag nothing changes. Name the flag in the README.

See it work:

```sh
printf 'one two\nthree\nfour five six\n' | go run . -l
```

prints `3`, and without `-l` the same input prints `6`. Add a test; `./test` must still pass.

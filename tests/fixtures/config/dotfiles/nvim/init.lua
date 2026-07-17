-- Minimal nvim config for the test fixture.
--
-- It is here for the prune rule, not for nvim: this tree is deployed with
-- prune: false, because nvim writes lazy-lock.json back into its own config
-- directory. tests/cases.sh plants a file next to this one and proves a run
-- leaves it alone.
vim.opt.number = true
vim.opt.expandtab = true
vim.opt.shiftwidth = 2

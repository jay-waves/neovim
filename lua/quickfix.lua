local M = {}
local api = vim.api

function M.show(list, empty_message)
    vim.fn.setqflist({}, " ", list)
    if #list.items == 0 then
        vim.cmd.cclose()
        if empty_message then vim.notify(empty_message) end
    else
        vim.cmd("botright copen")
    end
end

function M.setup()
    local group = api.nvim_create_augroup("PersonalQuickfix", { clear = true })
    api.nvim_create_autocmd("FileType", {
        group = group,
        pattern = "qf",
        callback = function(args)
            vim.keymap.set("n", "q", "<Cmd>close<CR>", { buffer = args.buf, desc = "Close quickfix window" })
        end,
    })
    vim.keymap.set("n", "<leader>l", function()
        vim.diagnostic.open_float({
            scope = "line",
            source = true,
        })
    end, { desc = "Show line diagnostics" })
    vim.keymap.set("n", "<leader>L", function()
        if vim.fn.getloclist(0, { winid = 0 }).winid ~= 0 then
            vim.cmd("lclose")
        else
            vim.diagnostic.setloclist({ open = true })
        end
    end, { desc = "Toggle diagnostics loclist" })
end

return M

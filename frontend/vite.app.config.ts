import { defineConfig, mergeConfig } from 'vite'
import base from './vite.config'

// The stratus-app window page: built next to the shell server, which embeds it.
export default mergeConfig(base, defineConfig({
  build: {
    outDir: '../cmd/stratus-app/internal/shell/dist',
    emptyOutDir: false,
    rollupOptions: { input: 'app.html' },
  },
}))

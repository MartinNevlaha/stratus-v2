import { mount } from 'svelte'
import App from './App.svelte'
import { blockStrayFileDrops } from '$lib/fileDrop'

blockStrayFileDrops(window)

mount(App, { target: document.getElementById('app')! })

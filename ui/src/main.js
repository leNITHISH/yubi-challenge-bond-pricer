// main.js: starts the app. It takes the App component (App.svelte) and
// draws it inside <div id="app"> on index.html.
import { mount } from 'svelte';
import App from './App.svelte';

mount(App, { target: document.getElementById('app') });

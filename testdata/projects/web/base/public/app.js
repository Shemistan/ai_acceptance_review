import { courses } from "./courses.js"

const panel = document.querySelector("#panel")
const toggle = document.querySelector("#toggle")
const available = document.querySelector("#available")
const list = document.querySelector("#courses")

function render(items) {
  list.replaceChildren(...items.map(course => {
    const row = document.createElement("li")
    row.dataset.courseId = course.id
    row.textContent = course.name + (course.available ? " · Доступен" : " · Недоступен")
    return row
  }))
}

toggle.onclick = () => {
  panel.hidden = !panel.hidden
  toggle.setAttribute("aria-expanded", String(!panel.hidden))
}
panel.onsubmit = event => {
  event.preventDefault()
  render(courses)
}

render(courses)
document.body.dataset.ready = "true"

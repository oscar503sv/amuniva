package categorycatalog

type Kind string

const (
	Expense Kind = "EXPENSE"
	Income  Kind = "INCOME"
)

type Category struct {
	Kind Kind
	ES   string
	EN   string
}

// Defaults is the registration catalog. Migration 00014 freezes this version
// for existing users, and the catalog test checks the snapshot.
var Defaults = [...]Category{
	{Expense, "Comida", "Food"},
	{Expense, "Supermercado", "Groceries"},
	{Expense, "Transporte", "Transport"},
	{Expense, "Vivienda", "Housing"},
	{Expense, "Servicios", "Utilities"},
	{Expense, "Salud", "Health"},
	{Expense, "Educación", "Education"},
	{Expense, "Entretenimiento", "Entertainment"},
	{Expense, "Ropa", "Clothing"},
	{Expense, "Otros gastos", "Other expenses"},
	{Income, "Salario", "Salary"},
	{Income, "Negocio", "Business"},
	{Income, "Regalos", "Gifts"},
	{Income, "Otros ingresos", "Other income"},
}

func (c Category) Name(locale string) string {
	if locale == "en" {
		return c.EN
	}
	return c.ES
}
